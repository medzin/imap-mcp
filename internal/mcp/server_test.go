package mcp_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/errutil"
	"github.com/medzin/imap-mcp/internal/imap"
	"github.com/medzin/imap-mcp/internal/imaptest"
	"github.com/medzin/imap-mcp/internal/mcp"
)

func connect(t *testing.T, ctx context.Context, cfg imap.Config) *sdk.ClientSession {
	t.Helper()
	return connectClient(t, ctx, imap.New(cfg))
}

func connectClient(t *testing.T, ctx context.Context, mail *imap.Client) *sdk.ClientSession {
	t.Helper()
	t.Cleanup(mail.Close)
	server := httptest.NewServer(mcp.NewHandler(mail))
	t.Cleanup(server.Close)
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "dev"}, nil)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestIntegrationConnectionPool(t *testing.T) {
	server := imaptest.NewServer(t)
	server.CreateFolder(t, "Archive")
	for _, folder := range []string{"INBOX", "Archive"} {
		server.AddMessage(t, folder, imaptest.Message{Raw: "Subject: " + folder + "\n\nBody\n"})
	}
	search := func(t *testing.T, session *sdk.ClientSession, folder string) func() {
		result := callToolAsync(t, t.Context(), session, &sdk.CallToolParams{
			Name: "search_messages", Arguments: map[string]string{"folder": folder},
		})
		return func() {
			t.Helper()
			got := <-result
			if got == nil || got.IsError {
				t.Fatalf("search %s failed: %+v", folder, got)
			}
			messages := got.StructuredContent.(map[string]any)["messages"].([]any)
			if len(messages) != 1 || messages[0].(map[string]any)["subject"] != folder {
				t.Errorf("search %s returned %v", folder, messages)
			}
		}
	}

	t.Run("concurrent searches", func(t *testing.T) {
		proxy := newPoolProxy(t, server.Config())
		mail := imap.New(proxy.cfg)
		session := connectClient(t, t.Context(), mail)
		var checks []func()
		for range 3 {
			checks = append(checks, search(t, session, "INBOX"), search(t, session, "Archive"))
		}
		// Two searches must wait and reuse a connection. Only four handshakes can complete.
		proxy.forward(t, 4)
		for _, check := range checks {
			check()
		}
		proxy.waitClosed(t, 2)
		select {
		case <-proxy.closed:
			t.Fatal("expected two idle connections")
		case <-time.After(100 * time.Millisecond):
		}
		mail.Close()
		proxy.waitClosed(t, 2)
		commands := server.Commands(t)
		for _, name := range []string{"EXAMINE", "UID SEARCH", "UID FETCH"} {
			if commands[name].Successful != len(checks) {
				t.Errorf("expected %d successful %s commands, got %v", len(checks), name, commands)
			}
		}
	})

	t.Run("idle expiration", func(t *testing.T) {
		cfg := server.Config()
		cfg.IdleTimeout = 200 * time.Millisecond
		proxy := newPoolProxy(t, cfg)
		session := connect(t, t.Context(), proxy.cfg)
		before := server.Commands(t)["LIST"].Successful
		for range 2 {
			result := callToolAsync(t, t.Context(), session, &sdk.CallToolParams{Name: "list_folders"})
			proxy.forward(t, 1)
			listedFolders(t, <-result)
			proxy.waitClosed(t, 1)
		}
		if got := server.Commands(t)["LIST"].Successful - before; got != 2 {
			t.Errorf("expected two successful LIST commands, got %d", got)
		}
	})

	t.Run("connection loss", func(t *testing.T) {
		proxy := newPoolProxy(t, server.Config())
		session := connect(t, t.Context(), proxy.cfg)
		before := server.Commands(t)
		check := search(t, session, "Archive")
		conn := proxy.forward(t, 1)[0]
		check()
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
		proxy.waitClosed(t, 1)
		check = search(t, session, "INBOX")
		proxy.forward(t, 1)
		check()
		got, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "list_folders"})
		if err != nil {
			t.Fatal(err)
		}
		listedFolders(t, got)
		commands := server.Commands(t)
		for name, want := range map[string]int{"EXAMINE": 2, "UID SEARCH": 2, "UID FETCH": 2, "LIST": 1} {
			if got := commands[name].Successful - before[name].Successful; got != want {
				t.Errorf("expected %d successful %s commands, got %d", want, name, got)
			}
		}
	})
}

// Forward TLS unchanged so the test can hold and drop real Dovecot connections.
type poolProxy struct {
	cfg      imap.Config
	listener *net.TCPListener
	upstream string
	closed   chan struct{}
}

func newPoolProxy(t *testing.T, cfg imap.Config) *poolProxy {
	t.Helper()
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	upstream := cfg.Addr
	cfg.Addr = fmt.Sprintf("localhost:%d", listener.Addr().(*net.TCPAddr).Port)
	return &poolProxy{cfg, listener, upstream, make(chan struct{}, 4)}
}

func (p *poolProxy) forward(t *testing.T, n int) []net.Conn {
	t.Helper()
	if err := p.listener.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conns := make([]net.Conn, n)
	for i := range conns {
		conn, err := p.listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		conns[i] = conn
	}
	for _, conn := range conns {
		remote, err := new(net.Dialer).DialContext(t.Context(), "tcp", p.upstream)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			defer errutil.Ignore(conn.Close)
			_, _ = io.Copy(conn, remote)
		}()
		go func() {
			defer errutil.Ignore(remote.Close)
			_, _ = io.Copy(remote, conn)
			p.closed <- struct{}{}
		}()
	}
	return conns
}

func (p *poolProxy) waitClosed(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for range n {
		select {
		case <-p.closed:
		case <-deadline:
			t.Fatal("connection still open")
		}
	}
}

func TestToolArgumentErrorsRedactInput(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	session := connect(t, t.Context(), imap.Config{})
	const private = "private excerpt"
	for _, params := range []*sdk.CallToolParams{
		{Name: "search_messages", Arguments: map[string]any{"body": []string{private}}},
		{Name: "get_folder_status", Arguments: map[string]any{"folder": []string{private}}},
	} {
		logs.Reset()
		got, err := session.CallTool(t.Context(), params)
		if err != nil {
			t.Fatal(err)
		}
		checkToolError(t, got, "Invalid tool arguments")
		if strings.Contains(logs.String(), private) || strings.Count(logs.String(), "\n") != 1 {
			t.Errorf("expected one sanitized log for %s", params.Name)
		}
	}
}

func TestToolsReadOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	session := connect(t, ctx, imap.Config{})
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"list_folders", "get_folder_status", "search_messages"} {
		i := slices.IndexFunc(tools.Tools, func(tool *sdk.Tool) bool { return tool.Name == name })
		if i < 0 || tools.Tools[i].Annotations == nil || !tools.Tools[i].Annotations.ReadOnlyHint {
			t.Errorf("expected a read-only %s tool", name)
			continue
		}
		if name == "list_folders" && !strings.Contains(tools.Tools[i].Description, "get_folder_status") {
			t.Error("list_folders should recommend get_folder_status for unavailable counts")
		}
	}
}

func startTool(t *testing.T, params *sdk.CallToolParams) (*tls.Conn, context.CancelFunc, <-chan *sdk.CallToolResult) {
	t.Helper()
	cfg, accept := imaptest.NewScriptedServer(t)
	session := connect(t, t.Context(), cfg)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	result := callToolAsync(t, ctx, session, params)
	return accept(), cancel, result
}

func callToolAsync(t *testing.T, ctx context.Context, session *sdk.ClientSession, params *sdk.CallToolParams) <-chan *sdk.CallToolResult {
	t.Helper()
	result := make(chan *sdk.CallToolResult, 1)
	go func() {
		res, err := session.CallTool(ctx, params)
		if err != nil && ctx.Err() == nil {
			t.Error(err)
		}
		result <- res
	}()
	return result
}

func checkToolError(t *testing.T, result *sdk.CallToolResult, want string) {
	t.Helper()
	if result == nil || !result.IsError || result.GetError() != nil || result.StructuredContent != nil || len(result.Content) != 1 {
		t.Fatalf("expected tool error, got %+v", result)
	}
	if msg, ok := result.Content[0].(*sdk.TextContent); !ok || msg.Text != want {
		t.Fatalf("expected %q, got %+v", want, result.Content[0])
	}
}
