package imap

import (
	"context"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/medzin/imap-mcp/internal/errutil"
)

type idleConn struct {
	client *imapclient.Client
	timer  *time.Timer
}

type connPool struct {
	idleTimeout time.Duration
	slots       chan struct{}
	mu          sync.Mutex
	idle        [2]idleConn
	lifetime    context.Context
	cancel      context.CancelFunc
	closeOnce   sync.Once
}

func newConnPool(idleTimeout time.Duration) *connPool {
	if idleTimeout == 0 {
		idleTimeout = 5 * time.Minute
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &connPool{
		idleTimeout: idleTimeout, slots: make(chan struct{}, 4),
		lifetime: ctx, cancel: cancel,
	}
}

func (p *connPool) Close() {
	p.closeOnce.Do(func() {
		p.cancel()
		// Take every slot so no operation can return another idle connection.
		for range cap(p.slots) {
			p.slots <- struct{}{}
		}
		for client := p.takeIdle(); client != nil; client = p.takeIdle() {
			errutil.Ignore(client.Close)
		}
	})
}

// acquire reserves one slot and deadline across the wait and any retry.
func (p *connPool) acquire(ctx context.Context, timeout time.Duration) (context.Context, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	select {
	case p.slots <- struct{}{}:
	case <-ctx.Done():
		cancel()
		return nil, nil, ctx.Err()
	case <-p.lifetime.Done():
		cancel()
		return nil, nil, p.lifetime.Err()
	}
	stop := context.AfterFunc(p.lifetime, cancel)
	release := func() {
		stop()
		cancel()
		<-p.slots
	}
	// The slot and cancellation may have become ready together.
	if err := p.lifetime.Err(); err != nil {
		release()
		return nil, nil, err
	}
	if err := ctx.Err(); err != nil {
		release()
		return nil, nil, err
	}
	return ctx, release, nil
}

func (p *connPool) takeIdle() *imapclient.Client {
	for i := range p.idle {
		p.mu.Lock()
		conn := p.idle[i]
		p.idle[i] = idleConn{}
		p.mu.Unlock()
		if conn.client == nil {
			continue
		}
		if conn.timer.Stop() && conn.client.State() != imap.ConnStateLogout {
			return conn.client
		}
		errutil.Ignore(conn.client.Close)
	}
	return nil
}

func (p *connPool) putIdle(client *imapclient.Client) {
	p.mu.Lock()
	for i, conn := range p.idle {
		if conn.client != nil && conn.client.State() != imap.ConnStateLogout {
			continue
		}
		if conn.timer != nil {
			conn.timer.Stop()
		}
		timer := time.AfterFunc(p.idleTimeout, func() {
			errutil.Ignore(client.Close)
			p.mu.Lock()
			if p.idle[i].client == client {
				p.idle[i] = idleConn{}
			}
			p.mu.Unlock()
		})
		p.idle[i] = idleConn{client, timer}
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	errutil.Ignore(client.Close)
}
