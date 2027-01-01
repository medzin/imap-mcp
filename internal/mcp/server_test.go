package mcp_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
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
	"github.com/medzin/imap-mcp/internal/mcp"
)

func connect(t *testing.T, ctx context.Context, cfg imap.Config) *sdk.ClientSession {
	t.Helper()
	server := httptest.NewServer(mcp.NewHandler(imap.New(cfg)))
	t.Cleanup(server.Close)
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "dev"}, nil)
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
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
	cert := httptest.NewTLSServer(nil)
	cert.Close()
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	listener, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer errutil.Ignore(listener.Close)
	deadline := time.Now().Add(5 * time.Second)
	if err := listener.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	session := connect(t, t.Context(), imap.Config{
		Addr: listener.Addr().String(), Roots: roots, Timeout: 10 * time.Second,
		Username: "tester", Password: "dummy",
	})
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
	t.Cleanup(cancel)
	result := make(chan *sdk.CallToolResult, 1)
	go func() {
		res, err := session.CallTool(ctx, params)
		if err != nil && ctx.Err() == nil {
			t.Error(err)
		}
		result <- res
	}()
	raw, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	conn := tls.Server(raw, cert.TLS)
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	return conn, cancel, result
}

func readCommand(t *testing.T, r *bufio.Reader) (tag, command string) {
	t.Helper()
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	tag, command, ok := strings.Cut(strings.TrimSuffix(line, "\r\n"), " ")
	if !ok || tag == "" || command == "" {
		t.Fatal("expected a tagged IMAP command")
	}
	return tag, command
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
