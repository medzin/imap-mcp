package mcp_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"reflect"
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

func TestListFoldersReadOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	session := connect(t, ctx, imap.Config{})
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(tools.Tools, func(tool *sdk.Tool) bool {
		return tool.Name == "list_folders" && tool.Annotations != nil && tool.Annotations.ReadOnlyHint
	}) {
		t.Fatalf("expected a read-only list_folders tool, got %+v", tools.Tools)
	}
}

func callListFolders(t *testing.T, cfg imap.Config) *sdk.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	session := connect(t, ctx, cfg)
	result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "list_folders"})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func listedFolders(t *testing.T, result *sdk.CallToolResult) map[string]map[string]any {
	t.Helper()
	if result == nil || result.IsError {
		t.Fatalf("list_folders failed: %+v", result)
	}
	content, _ := result.StructuredContent.(map[string]any)
	folders, ok := content["folders"].([]any)
	if !ok {
		t.Fatal("expected a folders array")
	}
	byName := make(map[string]map[string]any, len(folders))
	for i, item := range folders {
		folder, _ := item.(map[string]any)
		name, ok := folder["name"].(string)
		if !ok {
			t.Fatalf("folders[%d] has no string name", i)
		}
		if _, exists := byName[name]; exists {
			t.Fatalf("duplicate folder %q", name)
		}
		byName[name] = folder
	}
	return byName
}

func startListFolders(t *testing.T) (*tls.Conn, context.CancelFunc, <-chan *sdk.CallToolResult) {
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
		res, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "list_folders"})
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

func TestCancelListFolders(t *testing.T) {
	conn, cancel, result := startListFolders(t)
	if _, err := io.WriteString(conn, "* OK Ready\r\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.HasSuffix(line, " CAPABILITY\r\n") {
		t.Fatalf("expected CAPABILITY, got %q (%v)", line, err)
	}
	cancel()
	if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("expected connection close after cancellation, got %v", err)
	}
	<-result
}

func TestLoginDisabled(t *testing.T) {
	conn, _, result := startListFolders(t)
	if _, err := io.WriteString(conn, "* OK [CAPABILITY IMAP4rev2 LOGINDISABLED] Ready\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
		t.Fatalf("expected connection close without credentials, got %v", err)
	}
	checkToolError(t, <-result, "IMAP LOGIN disabled")
}

func TestPreauthenticatedListFolders(t *testing.T) {
	for _, tt := range []struct {
		name, caps, wire, want string
	}{
		{"rev1", "IMAP4rev1 LOGINDISABLED LIST-EXTENDED LIST-STATUS", "R&-D", "R&D"},
		{"dual revision", "IMAP4rev1 IMAP4rev2 LIST-EXTENDED LIST-STATUS", "R&-D", "R&D"},
		{"rev2 ampersand", "IMAP4rev2", "R&D", "R&D"},
		{"rev2 literal hyphen", "IMAP4rev2", "R&-D", "R&-D"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn, _, result := startListFolders(t)
			if _, err := fmt.Fprintf(conn, "* PREAUTH [CAPABILITY %s] Ready\r\n", tt.caps); err != nil {
				t.Fatal(err)
			}
			line, err := bufio.NewReader(conn).ReadString('\n')
			tag, command, _ := strings.Cut(line, " ")
			if err != nil || !strings.HasPrefix(command, "LIST ") || !strings.Contains(command, "STATUS") {
				t.Fatalf("expected LIST with STATUS immediately after PREAUTH: %v", err)
			}
			if _, err := fmt.Fprintf(conn, "* LIST () \"/\" %q\r\n* STATUS %q (MESSAGES 2 UNSEEN 1)\r\n%s OK Done\r\n", tt.wire, tt.wire, tag); err != nil {
				t.Fatal(err)
			}
			folders := listedFolders(t, <-result)
			folder := folders[tt.want]
			if len(folders) != 1 || folder["total"] != json.Number("2") || folder["unread"] != json.Number("1") {
				t.Errorf("expected %q with 2 messages and 1 unread, got %v", tt.want, folders)
			}
		})
	}
}

func TestListFoldersDisconnect(t *testing.T) {
	conn, _, result := startListFolders(t)
	if _, err := io.WriteString(conn, "* PREAUTH [CAPABILITY IMAP4rev1] Ready\r\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(line, " LIST ") {
		t.Fatalf("expected LIST: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	checkToolError(t, <-result, "IMAP connection failed")
}

func TestLoginFailure(t *testing.T) {
	for _, tt := range []struct {
		name, reply, want string
	}{
		{"rejected", "NO [AUTHENTICATIONFAILED] Rejected tester with password dummy", "IMAP authentication failed"},
		{"plain rejection", "NO Login denied", "IMAP authentication failed"},
		{"unavailable", "NO [UNAVAILABLE] Backend down", "IMAP service unavailable"},
		{"lowercase code", "NO [unavailable] Backend down", "IMAP service unavailable"},
		{"protocol error", "BAD Invalid command", "IMAP LOGIN failed"},
		{"disconnect", "", "IMAP connection failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn, _, result := startListFolders(t)
			if _, err := io.WriteString(conn, "* OK [CAPABILITY IMAP4rev1] Ready\r\n"); err != nil {
				t.Fatal(err)
			}
			line, err := bufio.NewReader(conn).ReadString('\n')
			tag, command, _ := strings.Cut(line, " ")
			if err != nil || !strings.HasPrefix(command, "LOGIN ") {
				t.Fatalf("expected LOGIN, got %q (%v)", line, err)
			}
			if tt.reply == "" {
				if err := conn.Close(); err != nil {
					t.Fatal(err)
				}
			} else if _, err := io.WriteString(conn, tag+" "+tt.reply+"\r\n"); err != nil {
				t.Fatal(err)
			}
			checkToolError(t, <-result, tt.want)
		})
	}
}

func TestIntegrationListFolders(t *testing.T) {
	t.Run("extended", func(t *testing.T) {
		server := imaptest.NewServer(t)
		checkFolders(t, server, true)

		t.Run("bad password", func(t *testing.T) {
			cfg := server.Config()
			cfg.Password = "wrong"
			checkToolError(t, callListFolders(t, cfg), "IMAP authentication failed")
		})
		t.Run("untrusted certificate", func(t *testing.T) {
			cfg := server.Config()
			cfg.Roots = x509.NewCertPool()
			checkToolError(t, callListFolders(t, cfg), "IMAP TLS certificate verification failed")
		})
	})
	t.Run("basic", func(t *testing.T) {
		checkFolders(t, imaptest.NewBasicServer(t), false)
	})
}

func checkFolders(t *testing.T, server *imaptest.Server, wantCounts bool) {
	t.Helper()
	server.CreateFolder(t, "Sent")
	server.CreateFolder(t, "Poczta/Łódź & R&D")
	// Exercise a message larger than the Linux limit for a single command argument.
	server.AddMessage(t, "INBOX", imaptest.Message{Raw: "Subject: Unread\n\n" + strings.Repeat("Hello\n", 32768)})
	server.AddMessage(t, "INBOX", imaptest.Message{Raw: "Subject: Read\n\nHello\n", Seen: true})

	t.Run("discovery", func(t *testing.T) {
		got := listedFolders(t, callListFolders(t, server.Config()))
		var zero, one, two any
		if wantCounts {
			zero, one, two = json.Number("0"), json.Number("1"), json.Number("2")
		}
		for _, folder := range []struct {
			name          string
			selectable    bool
			specialUse    []any
			total, unread any
		}{
			{"INBOX", true, []any{}, two, one},
			{"Sent", true, []any{"Sent"}, zero, zero},
			{"Poczta", false, []any{}, nil, nil},
			{"Poczta/Łódź & R&D", true, []any{}, zero, zero},
		} {
			want := map[string]any{
				"name": folder.name, "delimiter": "/", "selectable": folder.selectable,
				"special_use": folder.specialUse, "total": folder.total, "unread": folder.unread,
			}
			if !reflect.DeepEqual(got[folder.name], want) {
				t.Errorf("got %#v, want %#v", got[folder.name], want)
			}
		}

		commands := server.Commands(t)
		if commands["CAPABILITY"].Successful == 0 {
			t.Error("expected a post-login CAPABILITY refresh")
		}
		if commands["LIST"].Successful == 0 || commands["STATUS"].Total != 0 {
			t.Error("expected LIST without standalone STATUS commands")
		}
	})
}

func checkToolError(t *testing.T, result *sdk.CallToolResult, want string) {
	t.Helper()
	if result == nil || !result.IsError || result.GetError() != nil || len(result.Content) != 1 {
		t.Fatalf("expected tool error, got %+v", result)
	}
	if msg, ok := result.Content[0].(*sdk.TextContent); !ok || msg.Text != want {
		t.Fatalf("expected %q, got %+v", want, result.Content[0])
	}
}
