package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/imap"
)

func (t tools) registerGetFolderStatus(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name:        "get_folder_status",
		Description: "Get the total and unread message counts for one selectable IMAP folder.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, t.getFolderStatus)
}

type folderStatusInput struct {
	Folder string `json:"folder" jsonschema:"Full folder name from list_folders"`
}

func (t tools) getFolderStatus(ctx context.Context, req *sdk.CallToolRequest, in folderStatusInput) (*sdk.CallToolResult, imap.FolderStatus, error) {
	status, err := t.mail.GetFolderStatus(ctx, in.Folder)
	if err != nil {
		return t.toolError(ctx, req.Params.Name, err), imap.FolderStatus{}, nil
	}
	return nil, status, nil
}
