package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/errutil"
	"github.com/medzin/imap-mcp/internal/imaptest"
)

type shutdownListener struct {
	net.Listener
	closed chan struct{}
}

func (l *shutdownListener) Close() error {
	err := l.Listener.Close()
	close(l.closed)
	return err
}

func TestGracefulShutdown(t *testing.T) {
	cfg, accept := imaptest.NewScriptedServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listener := &shutdownListener{ln, make(chan struct{})}
	run, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- serve(run, listener, cfg) }()

	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "dev"}, nil)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint: "http://" + ln.Addr().String() + "/mcp",
		// A spare connection with no request can keep Shutdown waiting until the test deadline.
		HTTPClient: &http.Client{Transport: &http.Transport{MaxConnsPerHost: 1}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer errutil.Ignore(session.Close)
	result := make(chan error, 1)
	go func() {
		got, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "list_folders"})
		if err == nil && got.IsError {
			err = fmt.Errorf("list_folders failed: %v", got.Content)
		}
		result <- err
	}()
	conn := accept()
	if _, err := io.WriteString(conn, "* PREAUTH [CAPABILITY IMAP4rev1] Ready\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	tag, command := imaptest.ReadCommand(t, reader)
	if !strings.HasPrefix(command, "LIST ") {
		t.Fatalf("expected LIST, got %q", command)
	}
	stop()
	select {
	case <-listener.closed:
	case <-ctx.Done():
		t.Fatal("shutdown did not stop accepting requests")
	}
	if _, err := fmt.Fprintf(conn, "* LIST () \"/\" INBOX\r\n%s OK Done\r\n", tag); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("server did not stop")
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("expected IMAP connection to close at shutdown, got %v", err)
	}
}

func TestServerErrorDetail(t *testing.T) {
	for _, tt := range []struct{ addr, want string }{
		{"testuser:dummy-password", "unknown port in MCP_ADDR"},
		{"127.0.0.1:65536", "invalid port in MCP_ADDR"},
		{"bad host:8080", "MCP_ADDR host not found"},
	} {
		_, err := net.ResolveTCPAddr("tcp", tt.addr)
		if err == nil {
			t.Fatalf("expected resolution to fail for %q", tt.addr)
		}
		if got := serverErrorDetail(&net.OpError{Op: "listen", Err: err}); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
	if got := serverErrorDetail(&net.DNSError{Err: "private details", Name: "private host"}); got != "MCP_ADDR lookup failed" {
		t.Errorf("unexpected lookup diagnostic: %q", got)
	}
	if got := serverErrorDetail(&net.OpError{Op: "listen", Err: syscall.EADDRINUSE}); got != syscall.EADDRINUSE.Error() {
		t.Errorf("lost bind failure: %q", got)
	}
}
