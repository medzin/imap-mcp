package imap

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"

	"github.com/emersion/go-imap/v2/imapclient"
)

func TestStaleIdleConnections(t *testing.T) {
	for _, mode := range []string{"expired", "disconnected"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pool := newConnPool(time.Second)
				defer pool.Close()
				_, first := addIdle(t, pool)
				_, second := addIdle(t, pool)
				if mode == "expired" {
					time.Sleep(time.Second)
				} else {
					_ = first.Close()
					_ = second.Close()
				}
				synctest.Wait()
				healthy, _ := addIdle(t, pool)
				if pool.takeIdle() != healthy {
					t.Fatal("stale entries displaced the healthy connection")
				}
				_ = healthy.Close()
			})
		})
	}
}

func addIdle(t *testing.T, pool *connPool) (*imapclient.Client, net.Conn) {
	t.Helper()
	local, peer := net.Pipe()
	t.Cleanup(func() { _ = peer.Close() })
	client := imapclient.New(local, nil)
	if _, err := io.WriteString(peer, "* PREAUTH [CAPABILITY IMAP4rev1] Ready\r\n"); err != nil {
		t.Fatal(err)
	}
	if err := client.WaitGreeting(); err != nil {
		t.Fatal(err)
	}
	pool.putIdle(client)
	return client, peer
}

func TestPoolWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := New(Config{Timeout: time.Minute})
		pool := client.pool
		defer client.Close()
		done := make(chan error, cap(pool.slots))
		list := func(ctx context.Context) {
			_, err := client.ListFolders(ctx)
			done <- err
		}
		for range cap(pool.slots) {
			addIdle(t, pool)
			go list(t.Context())
			synctest.Wait()
		}
		ctx, cancel := context.WithCancel(t.Context())
		go list(ctx)
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("waiting for connection: got %v, want cancellation", err)
		}
		if _, release, err := pool.acquire(t.Context(), time.Second); err == nil {
			release()
			t.Fatal("acquired a slot while the pool was full")
		} else if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting for connection: got %v, want timeout", err)
		}
		client.Close()
		for range cap(pool.slots) {
			if err := <-done; !errors.Is(err, context.Canceled) || !errors.Is(err, ErrListFolders) {
				t.Fatalf("active operation: got %v, want canceled LIST", err)
			}
		}
		if _, err := client.ListFolders(t.Context()); !errors.Is(err, context.Canceled) {
			t.Fatalf("after Close: got %v, want cancellation", err)
		}
	})
}
