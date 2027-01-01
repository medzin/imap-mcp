package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/imap"
)

func TestToolErrorRedactsCause(t *testing.T) {
	const private = "private server response with password dummy"
	for _, tt := range []struct {
		name string
		err  error
		want string
	}{
		{"greeting", imap.ErrGreeting, "IMAP greeting failed"},
		{"capability", imap.ErrCapability, "IMAP capability discovery failed"},
		{"enable", imap.ErrEnable, "IMAP capability negotiation failed"},
		{"list", imap.ErrListFolders, "IMAP folder listing failed"},
		{"invalid folder", imap.ErrInvalidFolder, "Invalid IMAP folder name"},
		{"unavailable folder", imap.ErrFolderUnavailable, "IMAP folder does not exist or is not selectable"},
		{"status", imap.ErrFolderStatus, "IMAP folder status retrieval failed"},
		{"examine", imap.ErrExamine, "IMAP folder selection failed"},
		{"search", imap.ErrSearch, "IMAP message search failed"},
		{"fetch", imap.ErrFetch, "IMAP message metadata retrieval failed"},
		{"dates", imap.ErrInvalidDates, "Use YYYY-MM-DD dates with sent_since earlier than sent_before"},
		{"authentication", imap.ErrAuthentication, "IMAP authentication failed"},
		{"disabled", imap.ErrLoginDisabled, "IMAP LOGIN disabled"},
		{"unavailable", imap.ErrUnavailable, "IMAP service unavailable"},
		{"login", imap.ErrLogin, "IMAP LOGIN failed"},
		{"certificate", imap.ErrTLSCertificate, "IMAP TLS certificate verification failed"},
		{"disconnect", fmt.Errorf("%w: %w", imap.ErrConnection, io.ErrUnexpectedEOF), "IMAP connection failed"},
		{"timeout", fmt.Errorf("%w: %w", context.DeadlineExceeded, imap.ErrGreeting), context.DeadlineExceeded.Error()},
		{"canceled", fmt.Errorf("%w: %w", context.Canceled, imap.ErrConnection), context.Canceled.Error()},
		{"unknown", errors.New(private), "IMAP operation failed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			handler := tools{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
			cause := fmt.Errorf("%s: %w", private, tt.err)
			tool := "test_" + strings.ReplaceAll(tt.name, " ", "_")
			result := handler.toolError(t.Context(), tool, cause)
			if !result.IsError || !errors.Is(result.GetError(), cause) {
				t.Fatal("expected the original error on the server")
			}
			wire, err := json.Marshal(result)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(wire, []byte(private)) || bytes.Contains(logs.Bytes(), []byte(private)) {
				t.Fatal("private details reached the client or logs")
			}
			var record struct{ Tool, Operation, Category, Detail, Level string }
			if err := json.Unmarshal(logs.Bytes(), &record); err != nil {
				t.Fatalf("expected one log record: %v", err)
			}
			failure := imap.Classify(cause)
			if record.Tool != tool || record.Operation != failure.Operation || record.Category != failure.Category || record.Detail != failure.Detail {
				t.Errorf("unexpected log record: %+v", record)
			}
			level := "ERROR"
			if errors.Is(cause, context.Canceled) {
				level = "INFO"
			}
			if record.Level != level {
				t.Errorf("got log level %s, want %s", record.Level, level)
			}
			if len(result.Content) != 1 {
				t.Fatalf("expected one response, got %d", len(result.Content))
			}
			if msg, ok := result.Content[0].(*sdk.TextContent); !ok || msg.Text != tt.want {
				t.Fatalf("expected %q, got %+v", tt.want, result.Content)
			}
		})
	}
}

func TestHandledToolErrorKeepsItsContent(t *testing.T) {
	var logs bytes.Buffer
	handler := tools{logger: slog.New(slog.NewJSONHandler(&logs, nil))}
	req := &sdk.CallToolRequest{Params: &sdk.CallToolParamsRaw{Name: "search_messages"}}
	result := handler.toolError(t.Context(), req.Params.Name, imap.ErrFetch)
	result.Content = append(result.Content, &sdk.TextContent{Text: "Try again"})
	next := handler.redactArgumentErrors(func(context.Context, string, sdk.Request) (sdk.Result, error) {
		return result, nil
	})
	got, err := next(t.Context(), "tools/call", req)
	if err != nil || got != result || len(result.Content) != 2 || bytes.Count(logs.Bytes(), []byte("\n")) != 1 {
		t.Fatalf("expected the original response and one log, got %v, %v, %s", got, err, logs.String())
	}
}
