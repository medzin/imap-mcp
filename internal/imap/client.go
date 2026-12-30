package imap

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/medzin/imap-mcp/internal/errutil"
)

type Config struct {
	Addr     string
	Username string
	Password string
	Timeout  time.Duration
	Roots    *x509.CertPool
}

type Client struct {
	cfg Config
}

func New(cfg Config) *Client {
	return &Client{cfg: cfg}
}

func (c *Client) withConn(ctx context.Context, run func(*imapclient.Client, imap.CapSet) error) (err error) {
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()
	defer func() {
		if err == nil {
			err = ctx.Err()
		} else if cause := ctx.Err(); cause != nil && !errors.Is(err, cause) {
			err = fmt.Errorf("%w: %w", cause, err)
		}
	}()

	dialer := tls.Dialer{Config: &tls.Config{RootCAs: c.cfg.Roots, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", c.cfg.Addr)
	if err != nil {
		if _, ok := errors.AsType[*tls.CertificateVerificationError](err); ok {
			return ErrTLSCertificate.wrap(err)
		}
		return ErrConnection.wrap(err)
	}

	// go-imap manages its own deadlines, so close the socket to interrupt a blocked command.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	client := imapclient.New(conn, nil)
	defer errutil.Ignore(client.Close)
	if err := client.WaitGreeting(); err != nil {
		return ErrGreeting.wrap(err)
	}
	caps := client.Caps()
	if caps == nil {
		return ErrCapability
	}
	if client.State() == imap.ConnStateAuthenticated {
		return run(client, caps)
	}
	if caps.Has(imap.CapLoginDisabled) {
		return ErrLoginDisabled
	}
	if err := client.Login(c.cfg.Username, c.cfg.Password).Wait(); err != nil {
		return loginError(err)
	}
	// Login can complete before go-imap invalidates the pre-login capability cache.
	caps, err = client.Capability().Wait()
	if err != nil {
		return ErrCapability.wrap(err)
	}
	return run(client, caps)
}
