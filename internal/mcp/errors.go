package mcp

import (
	"context"
	"log/slog"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/imap"
)

var toolMessages = map[error]string{
	context.Canceled:         context.Canceled.Error(),
	context.DeadlineExceeded: context.DeadlineExceeded.Error(),
	imap.ErrConnection:       "IMAP connection failed",
	imap.ErrTLSCertificate:   "IMAP TLS certificate verification failed",
	imap.ErrGreeting:         "IMAP greeting failed",
	imap.ErrCapability:       "IMAP capability discovery failed",
	imap.ErrEnable:           "IMAP capability negotiation failed",
	imap.ErrLoginDisabled:    "IMAP LOGIN disabled",
	imap.ErrAuthentication:   "IMAP authentication failed",
	imap.ErrUnavailable:      "IMAP service unavailable",
	imap.ErrLogin:            "IMAP LOGIN failed",
	imap.ErrListFolders:      "IMAP folder listing failed",

	imap.ErrInvalidFolder:     "Invalid IMAP folder name",
	imap.ErrFolderUnavailable: "IMAP folder does not exist or is not selectable",
	imap.ErrFolderStatus:      "IMAP folder status retrieval failed",

	imap.ErrInvalidSearch: "Invalid IMAP folder or search text",
	imap.ErrInvalidDates:  "Use YYYY-MM-DD dates with sent_since earlier than sent_before",
	imap.ErrInvalidPage:   "Use a limit of 1 to 100 and pass the previous next_cursor unchanged",
	imap.ErrFolderChanged: "IMAP folder changed. Restart the search",
	imap.ErrExamine:       "IMAP folder selection failed",
	imap.ErrSearch:        "IMAP message search failed",
	imap.ErrFetch:         "IMAP message metadata retrieval failed",
}

type handledToolError struct{ error }

func (e handledToolError) Unwrap() error { return e.error }

func (t tools) redactArgumentErrors(next sdk.MethodHandler) sdk.MethodHandler {
	return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
		result, err := next(ctx, method, req)
		call, ok := result.(*sdk.CallToolResult)
		if !ok || call == nil || !call.IsError {
			return result, err
		}
		if _, handled := call.GetError().(handledToolError); handled {
			return result, err
		}
		t.logger.ErrorContext(ctx, "Invalid tool arguments", "tool", req.(*sdk.CallToolRequest).Params.Name)
		call.Content = []sdk.Content{&sdk.TextContent{Text: "Invalid tool arguments"}}
		return result, err
	}
}

func (t tools) toolError(ctx context.Context, tool string, err error) *sdk.CallToolResult {
	failure := imap.Classify(err)
	attrs := []slog.Attr{
		slog.String("tool", tool),
		slog.String("operation", failure.Operation),
		slog.String("category", failure.Category),
	}
	if failure.Detail != "" {
		attrs = append(attrs, slog.String("detail", failure.Detail))
	}
	if failure.Kind == context.Canceled {
		t.logger.LogAttrs(ctx, slog.LevelInfo, "IMAP tool canceled", attrs...)
	} else {
		t.logger.LogAttrs(ctx, slog.LevelError, "IMAP tool failed", attrs...)
	}

	message, ok := toolMessages[failure.Kind]
	if !ok {
		message = "IMAP operation failed"
	}
	// SetError copies err.Error() to the wire unless Content is already populated.
	result := &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: message}}}
	result.SetError(handledToolError{err})
	return result
}
