package mcp_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/imaptest"
)

func TestGetFolderStatusIncompleteReply(t *testing.T) {
	for _, tt := range []struct{ name, reply string }{
		{"missing total", "UNSEEN 1"},
		{"missing unread", "MESSAGES 2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn, _, result := startTool(t, &sdk.CallToolParams{
				Name: "get_folder_status", Arguments: map[string]string{"folder": "INBOX"},
			})
			if _, err := io.WriteString(conn, "* PREAUTH [CAPABILITY IMAP4rev1] Ready\r\n"); err != nil {
				t.Fatal(err)
			}
			tag, command := imaptest.ReadCommand(t, bufio.NewReader(conn))
			if !strings.HasPrefix(command, "STATUS INBOX ") {
				t.Fatalf("expected STATUS INBOX, got %q", command)
			}
			if _, err := fmt.Fprintf(conn, "* STATUS INBOX (%s)\r\n%s OK Done\r\n", tt.reply, tag); err != nil {
				t.Fatal(err)
			}
			checkToolError(t, <-result, "IMAP folder status retrieval failed")
		})
	}
}

func TestIntegrationGetFolderStatus(t *testing.T) {
	server := imaptest.NewBasicServer(t)
	const child = "Poczta/Łódź & R&D"
	server.CreateFolder(t, child)
	server.AddMessage(t, "INBOX", imaptest.Message{Raw: "Subject: Unread\n\nHello\n"})
	server.AddMessage(t, "INBOX", imaptest.Message{Raw: "Subject: Read\n\nHello\n", Flags: `\Seen`})

	session := connect(t, t.Context(), server.Config())
	const unavailable = "IMAP folder does not exist or is not selectable"
	var wantStatus imaptest.CommandStats
	for _, tt := range []struct {
		name, folder  string
		total, unread json.Number
		wantErr       string
	}{
		{name: "inbox", folder: "inbox", total: "2", unread: "1"},
		{name: "empty", folder: child, total: "0", unread: "0"},
		{name: "missing", folder: "Missing", wantErr: unavailable},
		{name: "non-selectable", folder: "Poczta", wantErr: unavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := session.CallTool(t.Context(), &sdk.CallToolParams{
				Name: "get_folder_status", Arguments: map[string]string{"folder": tt.folder},
			})
			if err != nil {
				t.Fatal(err)
			}
			wantStatus.Total++
			if tt.wantErr != "" {
				checkToolError(t, got, tt.wantErr)
				return
			}
			wantStatus.Successful++
			want := map[string]any{"total": tt.total, "unread": tt.unread}
			if got.IsError || !reflect.DeepEqual(got.StructuredContent, want) {
				t.Errorf("status of %q = %+v, want %v", tt.folder, got, want)
			}
		})
	}
	commands := server.Commands(t)
	if commands["STATUS"] != wantStatus || commands["LIST"].Total != 0 {
		t.Errorf("expected STATUS %+v without LIST, got %v", wantStatus, commands)
	}
}
