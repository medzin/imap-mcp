package mcp_test

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/imap"
	"github.com/medzin/imap-mcp/internal/imaptest"
)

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
	return startTool(t, &sdk.CallToolParams{Name: "list_folders"})
}

func TestCancelListFolders(t *testing.T) {
	conn, cancel, result := startListFolders(t)
	if _, err := io.WriteString(conn, "* OK Ready\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	if _, command := imaptest.ReadCommand(t, reader); command != "CAPABILITY" {
		t.Fatalf("expected CAPABILITY, got %q", command)
	}
	cancel()
	if _, err := reader.ReadByte(); err != io.EOF {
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
			tag, command := imaptest.ReadCommand(t, bufio.NewReader(conn))
			if !strings.HasPrefix(command, "LIST ") || !strings.Contains(command, "STATUS") {
				t.Fatalf("expected LIST with STATUS immediately after PREAUTH, got %q", command)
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

func TestListFoldersOverlappingCapabilities(t *testing.T) {
	conn, _, result := startListFolders(t)
	reader := bufio.NewReader(conn)
	if _, err := io.WriteString(conn, "* OK [CAPABILITY IMAP4rev1] Ready\r\n"); err != nil {
		t.Fatal(err)
	}
	tag, command := imaptest.ReadCommand(t, reader)
	if !strings.HasPrefix(command, "LOGIN ") {
		t.Fatal("expected LOGIN")
	}
	if _, err := fmt.Fprintf(conn, "%s OK Logged in\r\n", tag); err != nil {
		t.Fatal(err)
	}
	// go-imap refreshes capabilities alongside our explicit request when LOGIN omits them.
	// If an upgrade removes that overlap, the second read will time out. Retire this test then.
	first, cmd1 := imaptest.ReadCommand(t, reader)
	second, cmd2 := imaptest.ReadCommand(t, reader)
	if cmd1 != "CAPABILITY" || cmd2 != "CAPABILITY" {
		t.Fatal("expected overlapping CAPABILITY commands")
	}
	const caps = "* CAPABILITY IMAP4rev1 LIST-EXTENDED LIST-STATUS\r\n"
	if _, err := fmt.Fprintf(conn, caps+caps+"%s OK Done\r\n%s OK Done\r\n", first, second); err != nil {
		t.Fatal(err)
	}
	tag, command = imaptest.ReadCommand(t, reader)
	if !strings.HasPrefix(command, "LIST ") || !strings.Contains(command, "STATUS") {
		t.Fatalf("expected LIST with STATUS, got %q", command)
	}
	if _, err := fmt.Fprintf(conn, "* LIST () \"/\" INBOX\r\n* STATUS INBOX (MESSAGES 2 UNSEEN 1)\r\n%s OK Done\r\n", tag); err != nil {
		t.Fatal(err)
	}
	if folder := listedFolders(t, <-result)["INBOX"]; folder["total"] != json.Number("2") || folder["unread"] != json.Number("1") {
		t.Errorf("missing bulk counts: %v", folder)
	}
}

func TestListFoldersUTF8Only(t *testing.T) {
	for _, tt := range []struct{ name, enabled, reply, wantErr string }{
		{"enabled", "* ENABLED UTF8=ACCEPT\r\n", "OK Done", ""},
		{"not confirmed", "* ENABLED\r\n", "OK Done", "IMAP capability negotiation failed"},
		{"rejected", "", "NO [UNAVAILABLE] Backend down", "IMAP service unavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn, _, result := startListFolders(t)
			reader := bufio.NewReader(conn)
			if _, err := io.WriteString(conn, "* PREAUTH [CAPABILITY IMAP4rev1 ENABLE UTF8=ONLY] Ready\r\n"); err != nil {
				t.Fatal(err)
			}
			tag, command := imaptest.ReadCommand(t, reader)
			if command != "ENABLE UTF8=ACCEPT" {
				t.Fatalf("expected ENABLE UTF8=ACCEPT, got %q", command)
			}
			if _, err := fmt.Fprintf(conn, "%s%s %s\r\n", tt.enabled, tag, tt.reply); err != nil {
				t.Fatal(err)
			}
			if tt.wantErr != "" {
				checkToolError(t, <-result, tt.wantErr)
				return
			}
			tag, command = imaptest.ReadCommand(t, reader)
			if !strings.HasPrefix(command, "LIST ") {
				t.Fatalf("expected LIST, got %q", command)
			}
			const folder = "Łódź & R&D"
			if _, err := fmt.Fprintf(conn, "* LIST () \"/\" %q\r\n%s OK Done\r\n", folder, tag); err != nil {
				t.Fatal(err)
			}
			if listedFolders(t, <-result)[folder] == nil {
				t.Errorf("missing %q", folder)
			}
		})
	}
}

func TestListFoldersDisconnect(t *testing.T) {
	conn, _, result := startListFolders(t)
	if _, err := io.WriteString(conn, "* PREAUTH [CAPABILITY IMAP4rev1] Ready\r\n"); err != nil {
		t.Fatal(err)
	}
	if _, command := imaptest.ReadCommand(t, bufio.NewReader(conn)); !strings.HasPrefix(command, "LIST ") {
		t.Fatalf("expected LIST, got %q", command)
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
			tag, command := imaptest.ReadCommand(t, bufio.NewReader(conn))
			if !strings.HasPrefix(command, "LOGIN ") {
				t.Fatal("expected LOGIN")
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
	server.AddMessage(t, "INBOX", imaptest.Message{Raw: "Subject: Read\n\nHello\n", Flags: `\Seen`})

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
