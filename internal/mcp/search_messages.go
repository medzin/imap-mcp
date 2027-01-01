package mcp

import (
	"context"

	"github.com/google/jsonschema-go/jsonschema"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/imap"
)

func (t tools) registerSearchMessages(server *sdk.Server) {
	input, err := jsonschema.For[imap.SearchOptions](nil)
	if err != nil {
		panic(err)
	}
	cursor := input.Properties["cursor"]
	cursor.Properties["max_uid"].Minimum = new(1.0)
	cursor.Properties["uid_validity"].Minimum = new(1.0)
	sdk.AddTool(server, &sdk.Tool{
		Name:        "search_messages",
		InputSchema: input,
		Description: "Search one IMAP folder and return message metadata in descending UID order. " +
			"All filters must match. Text filters match substrings. Set a flag to false to exclude it. " +
			"If next_cursor is present, repeat the same filters and pass it unchanged as cursor.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, t.searchMessages)
}

func (t tools) searchMessages(ctx context.Context, req *sdk.CallToolRequest, in imap.SearchOptions) (*sdk.CallToolResult, imap.SearchResult, error) {
	result, err := t.mail.SearchMessages(ctx, in)
	if err != nil {
		return t.toolError(ctx, req.Params.Name, err), imap.SearchResult{}, nil
	}
	return nil, result, nil
}
