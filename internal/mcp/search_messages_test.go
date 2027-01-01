package mcp_test

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/imaptest"
)

func TestSearchMessagesRetryAfterPartialFetch(t *testing.T) {
	cfg, accept := imaptest.NewScriptedServer(t)
	session := connect(t, t.Context(), cfg)
	warmup := callToolAsync(t, t.Context(), session, &sdk.CallToolParams{Name: "list_folders"})
	conn := accept()
	reader := bufio.NewReader(conn)
	write := func(line string) {
		t.Helper()
		if _, err := io.WriteString(conn, line+"\r\n"); err != nil {
			t.Fatal(err)
		}
	}
	reply := func(want, data string) {
		t.Helper()
		tag, command := imaptest.ReadCommand(t, reader)
		if !strings.HasPrefix(command, want+" ") {
			t.Fatalf("expected %s, got %q", want, command)
		}
		write(data + "\r\n" + tag + " OK Done")
	}
	const greeting = "* PREAUTH [CAPABILITY IMAP4rev1] Ready"
	const metadata = `FLAGS () RFC822.SIZE 12 ENVELOPE (NIL "Test" NIL NIL NIL NIL NIL NIL NIL NIL)`
	write(greeting)
	reply("LIST", "* LIST () \"/\" INBOX")
	listedFolders(t, <-warmup)

	result := callToolAsync(t, t.Context(), session, &sdk.CallToolParams{
		Name: "search_messages", Arguments: map[string]int{"limit": 1},
	})
	reply("EXAMINE", "* 2 EXISTS\r\n* OK [UIDVALIDITY 321] Valid")
	reply("UID SEARCH", "* SEARCH 31 32")
	if _, command := imaptest.ReadCommand(t, reader); !strings.HasPrefix(command, "UID FETCH 32 ") {
		t.Fatalf("expected UID FETCH 32, got %q", command)
	}
	write("* 2 FETCH (UID 32 " + metadata + ")")
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	conn = accept()
	reader.Reset(conn)
	write(greeting)
	reply("EXAMINE", "* 1 EXISTS\r\n* OK [UIDVALIDITY 321] Valid")
	reply("UID SEARCH", "* SEARCH 33")
	reply("UID FETCH 33", "* 1 FETCH (UID 33 "+metadata+")")
	got := <-result
	if got == nil || got.IsError {
		t.Fatalf("retry failed: %+v", got)
	}
	page := got.StructuredContent.(map[string]any)
	messages := page["messages"].([]any)
	if _, more := page["next_cursor"]; more || len(messages) != 1 || messages[0].(map[string]any)["uid"] != json.Number("33") {
		t.Fatalf("expected only the retried page without a cursor, got %v", page)
	}
}

func TestSearchMessagesFetchMetadata(t *testing.T) {
	const envelope = `ENVELOPE (NIL "Test" NIL NIL NIL NIL NIL NIL NIL NIL)`
	const incomplete = "IMAP message metadata retrieval failed"
	for _, tt := range []struct {
		name, items, status, wantErr string
	}{
		{"missing flags", envelope + " RFC822.SIZE 12", "OK Done", incomplete},
		{"missing size", envelope + " FLAGS ()", "OK Done", incomplete},
		{"missing envelope", "FLAGS () RFC822.SIZE 12", "OK Done", incomplete},
		{"failed command", envelope, "NO [UNAVAILABLE] Backend down", "IMAP service unavailable"},
		{"empty flags and zero size", "FLAGS () RFC822.SIZE 0 " + envelope, "OK Done", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conn, _, result := startTool(t, &sdk.CallToolParams{Name: "search_messages"})
			reader := bufio.NewReader(conn)
			if _, err := io.WriteString(conn, "* PREAUTH [CAPABILITY IMAP4rev1] Ready\r\n"); err != nil {
				t.Fatal(err)
			}
			reply := func(data, status string) {
				t.Helper()
				tag, _ := imaptest.ReadCommand(t, reader)
				if _, err := fmt.Fprintf(conn, "%s\r\n%s %s\r\n", data, tag, status); err != nil {
					t.Fatal(err)
				}
			}
			reply("* 1 EXISTS\r\n* OK [UIDVALIDITY 321] Valid", "OK [READ-ONLY] Done")
			reply("* SEARCH 32", "OK Done")
			reply("* 1 FETCH (UID 32 "+tt.items+")", tt.status)
			got := <-result
			if tt.wantErr != "" {
				checkToolError(t, got, tt.wantErr)
				return
			}
			if got == nil || got.IsError {
				t.Fatalf("expected complete metadata, got %+v", got)
			}
			msg := got.StructuredContent.(map[string]any)["messages"].([]any)[0].(map[string]any)
			if !reflect.DeepEqual(msg["flags"], []any{}) || msg["size"] != json.Number("0") {
				t.Errorf("unexpected metadata: %v", msg)
			}
		})
	}
}

func TestIntegrationSearchMessages(t *testing.T) {
	server := imaptest.NewServer(t)
	server.CreateFolder(t, "Archive")
	const raw = "From: Alice <alice@example.org>\r\n" +
		"To: bob@example.org\r\nCc: carol@example.org\r\nBcc: dan@example.org\r\n" +
		"Date: Mon, 2 Jan 2023 15:04:05 +0100\r\nMessage-ID: <one@example.org>\r\n" +
		"Subject: Travel plans\r\n\r\nMeet at the station.\r\n"
	server.AddMessage(t, "INBOX", imaptest.Message{Raw: raw})
	server.AddMessage(t, "INBOX", imaptest.Message{
		Raw: "Subject: Travel receipts\nDate: Tue, 3 Jan 2023 09:00:00 +0000\n\nHotel\n", Flags: `\Seen`,
	})
	server.AddMessage(t, "INBOX", imaptest.Message{Raw: "Subject: News\n\nUpdate\n"})
	server.AddMessage(t, "Archive", imaptest.Message{Raw: "Subject: Archived\n\nUpdate\n"})

	session := connect(t, t.Context(), server.Config())
	call := func(t *testing.T, args map[string]any) *sdk.CallToolResult {
		t.Helper()
		got, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "search_messages", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	search := func(t *testing.T, args map[string]any, subjects ...string) map[string]any {
		t.Helper()
		got := call(t, args)
		page, _ := got.StructuredContent.(map[string]any)
		messages, ok := page["messages"].([]any)
		if got.IsError || !ok || len(messages) != len(subjects) {
			t.Fatalf("search(%v) = %+v, want %v", args, got, subjects)
		}
		for i, subject := range subjects {
			if messages[i].(map[string]any)["subject"] != subject {
				t.Fatalf("search(%v) = %v, want %v", args, messages, subjects)
			}
		}
		return page
	}

	t.Run("metadata and pagination", func(t *testing.T) {
		page := search(t, map[string]any{"limit": 2}, "News", "Travel receipts")
		messages := page["messages"].([]any)
		if messages[0].(map[string]any)["date"] != nil || !slices.Contains(messages[1].(map[string]any)["flags"].([]any), `\Seen`) {
			t.Errorf("unexpected date or flags: %v", messages)
		}
		cursor, ok := page["next_cursor"].(map[string]any)
		if !ok || cursor["uid_validity"] != page["uid_validity"] {
			t.Fatalf("invalid cursor: %v", page)
		}
		next := search(t, map[string]any{"limit": 2, "cursor": cursor}, "Travel plans")
		if _, more := next["next_cursor"]; more || next["uid_validity"] != page["uid_validity"] || page["uid_validity"] == nil {
			t.Errorf("unexpected pagination: %v then %v", page, next)
		}
		got := next["messages"].([]any)[0].(map[string]any)
		flags, ok := got["flags"].([]any)
		if !ok || slices.Contains(flags, `\Seen`) {
			t.Errorf("expected unread message, got flags %v", flags)
		}
		delete(got, "flags")
		want := map[string]any{
			"uid": cursor["max_uid"], "message_id": "one@example.org", "subject": "Travel plans",
			"from": []any{"alice@example.org"}, "to": []any{"bob@example.org"},
			"cc": []any{"carol@example.org"}, "bcc": []any{"dan@example.org"},
			"date": "2023-01-02T15:04:05+01:00", "size": json.Number(strconv.Itoa(len(raw))),
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %#v, want %#v", got, want)
		}
		search(t, map[string]any{"subject": "missing"})
		commands := server.Commands(t)
		if commands["EXAMINE"].Successful != 3 || commands["UID SEARCH"].Successful != 3 || commands["UID FETCH"].Total != 2 {
			t.Errorf("expected one UID FETCH per nonempty page, got %v", commands)
		}
	})

	t.Run("replaced folder", func(t *testing.T) {
		server.CreateFolder(t, "Pages")
		server.AddMessage(t, "Pages", imaptest.Message{Raw: "Subject: First\n\nBody\n"})
		server.AddMessage(t, "Pages", imaptest.Message{Raw: "Subject: Second\n\nBody\n"})
		page := search(t, map[string]any{"folder": "Pages", "limit": 1}, "Second")
		server.RenameFolder(t, "Pages", "OldPages")
		server.CreateFolder(t, "Pages")
		server.AddMessage(t, "Pages", imaptest.Message{Raw: "Subject: Replacement\n\nBody\n"})
		got := call(t, map[string]any{"folder": "Pages", "limit": 1, "cursor": page["next_cursor"]})
		checkToolError(t, got, "IMAP folder changed. Restart the search")
	})

	t.Run("date offsets", func(t *testing.T) {
		server.CreateFolder(t, "Dates")
		server.AddMessage(t, "Dates", imaptest.Message{Raw: "Subject: Normal\nDate: Tue, 2 Jan 2024 00:01:00 +0100\n\nBody\n"})
		server.AddMessage(t, "Dates", imaptest.Message{Raw: "Subject: Offset\nDate: Tue, 2 Jan 2024 00:01:00 +2400\n\nBody\n"})
		page := search(t, map[string]any{"folder": "Dates"}, "Offset", "Normal")
		messages := page["messages"].([]any)
		if messages[0].(map[string]any)["date"] != "2024-01-01T00:01:00Z" ||
			messages[1].(map[string]any)["date"] != "2024-01-02T00:01:00+01:00" {
			t.Errorf("unexpected dates: %v", messages)
		}
	})

	t.Run("legacy subject", func(t *testing.T) {
		server.CreateFolder(t, "Legacy")
		server.AddMessage(t, "Legacy", imaptest.Message{Raw: "Subject: =?ISO-8859-2?Q?=A3=F3d=BC?=\n\nBody\n"})
		search(t, map[string]any{"folder": "Legacy", "subject": "Łódź"}, "Łódź")
	})

	t.Run("filters", func(t *testing.T) {
		search(t, nil, "News", "Travel receipts", "Travel plans")
		search(t, map[string]any{"folder": "Archive"}, "Archived")
		search(t, map[string]any{"sender": "alice"}, "Travel plans")
		for _, recipient := range []string{"bob", "carol", "dan"} {
			search(t, map[string]any{"recipient": recipient}, "Travel plans")
		}
		search(t, map[string]any{"subject": "travel"}, "Travel receipts", "Travel plans")
		search(t, map[string]any{"body": "station"}, "Travel plans")
		search(t, map[string]any{"sent_since": "2023-01-03", "subject": "Travel"}, "Travel receipts")
		search(t, map[string]any{"sent_before": "2023-01-03", "subject": "Travel"}, "Travel plans")
		search(t, map[string]any{"sent_since": "2023-01-02", "sent_before": "2023-01-03"}, "Travel plans")
		search(t, map[string]any{"seen": true}, "Travel receipts")
		search(t, map[string]any{"seen": false, "subject": "Travel"}, "Travel plans")
	})

	t.Run("flags", func(t *testing.T) {
		server.CreateFolder(t, "Flags")
		flags := map[string]string{"flagged": `\Flagged`, "answered": `\Answered`, "draft": `\Draft`, "deleted": `\Deleted`}
		for name, flag := range flags {
			server.AddMessage(t, "Flags", imaptest.Message{Raw: "Subject: " + name + "\n\nBody\n", Flags: flag})
		}
		for name := range flags {
			search(t, map[string]any{"folder": "Flags", name: true}, name)
		}
	})

	t.Run("invalid inputs", func(t *testing.T) {
		for _, cursor := range []map[string]int{
			{"max_uid": 0, "uid_validity": 1}, {"max_uid": -1, "uid_validity": 1},
			{"max_uid": 1}, {"uid_validity": 1}, {"max_uid": 1, "uid_validity": 0},
		} {
			checkToolError(t, call(t, map[string]any{"cursor": cursor}), "Invalid tool arguments")
		}
		checkToolError(t, call(t, map[string]any{"limit": 101}), "Use a limit of 1 to 100 and pass the previous next_cursor unchanged")
		checkToolError(t, call(t, map[string]any{"body": "bad\x00text"}), "Invalid IMAP folder or search text")
		checkToolError(t, call(t, map[string]any{"sent_since": "2025-02-29"}), "Use YYYY-MM-DD dates with sent_since earlier than sent_before")
		checkToolError(t, call(t, map[string]any{"folder": "Missing"}), "IMAP folder does not exist or is not selectable")
	})
}
