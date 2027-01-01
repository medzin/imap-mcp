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
	result.SetError(err)
	return result
}
