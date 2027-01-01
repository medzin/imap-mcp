package imap

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"mime"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message/charset"

	"github.com/medzin/imap-mcp/internal/errutil"
)

type Config struct {
	Addr        string
	Username    string
	Password    string
	Timeout     time.Duration
	IdleTimeout time.Duration
	Roots       *x509.CertPool
}

type Client struct {
	cfg  Config
	pool *connPool
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg, pool: newConnPool(cfg.IdleTimeout)}
}

// Close cancels pending operations and waits for all connections to close.
func (c *Client) Close() {
	c.pool.Close()
}

// A read-only operation may run twice if a reused connection drops.
func (c *Client) withConn(ctx context.Context, run func(*imapclient.Client, imap.CapSet) error) (err error) {
	ctx, release, err := c.pool.acquire(ctx, c.cfg.Timeout)
	if err != nil {
		return err
	}
	defer release()
	defer func() {
		if err == nil {
			err = ctx.Err()
		} else if cause := ctx.Err(); cause != nil && !errors.Is(err, cause) {
			err = fmt.Errorf("%w: %w", cause, err)
		}
	}()

	if client := c.pool.takeIdle(); client != nil {
		err := c.use(ctx, client, run)
		if !errors.Is(err, ErrConnection) || ctx.Err() != nil {
			return err
		}
	}
	return c.use(ctx, nil, run)
}

func (c *Client) use(ctx context.Context, client *imapclient.Client, run func(*imapclient.Client, imap.CapSet) error) error {
	fresh := client == nil
	if fresh {
		var err error
		client, err = c.dial(ctx)
		if err != nil {
			return err
		}
	}

	// go-imap manages its own deadlines. Detach cancellation before handing the connection to another request.
	closeConn := func() { errutil.Ignore(client.Close) }
	stop := context.AfterFunc(ctx, closeConn)
	reuse := false
	defer func() {
		if stop() && reuse && ctx.Err() == nil {
			c.pool.putIdle(client)
		} else {
			closeConn()
		}
	}()
	if fresh {
		if err := c.authenticate(client); err != nil {
			return err
		}
	}
	err := run(client, client.Caps())
	reuse = err == nil
	return err
}

func (c *Client) dial(ctx context.Context) (*imapclient.Client, error) {
	dialer := tls.Dialer{Config: &tls.Config{RootCAs: c.cfg.Roots, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", c.cfg.Addr)
	if err != nil {
		if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
			return nil, ErrTLSCertificate.wrap(err)
		}
		return nil, ErrConnection.wrap(err)
	}

	return imapclient.New(conn, &imapclient.Options{
		WordDecoder: &mime.WordDecoder{CharsetReader: charset.Reader},
	}), nil
}

func (c *Client) authenticate(client *imapclient.Client) error {
	if err := client.WaitGreeting(); err != nil {
		return ErrGreeting.wrap(err)
	}
	caps := client.Caps()
	if caps == nil {
		return ErrCapability
	}
	if client.State() != imap.ConnStateAuthenticated {
		if caps.Has(imap.CapLoginDisabled) {
			return ErrLoginDisabled
		}
		if err := client.Login(c.cfg.Username, c.cfg.Password).Wait(); err != nil {
			return loginError(err)
		}
		// LOGIN can finish before cache invalidation. Wait for a refresh, then read
		// the shared cache because go-imap's concurrent refresh can receive both replies.
		if _, err := client.Capability().Wait(); err != nil {
			return ErrCapability.wrap(err)
		}
		caps = client.Caps()
		if caps == nil {
			return ErrCapability
		}
	}
	if caps.Has(imap.CapUTF8Only) {
		if !caps.Has(imap.CapEnable) {
			return ErrEnable
		}
		enabled, err := client.Enable(imap.CapUTF8Accept).Wait()
		if err != nil {
			return ErrEnable.wrap(err)
		}
		if !enabled.Caps.Has(imap.CapUTF8Accept) {
			return ErrEnable
		}
	}
	return nil
}
