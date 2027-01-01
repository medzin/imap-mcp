package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/imap"
)

func (t tools) registerListFolders(server *sdk.Server) {
	sdk.AddTool(server, &sdk.Tool{
		Name: "list_folders",
		Description: "List IMAP folders. Takes no arguments. Each folder includes its full name, hierarchy delimiter, " +
			"whether it can be selected, special uses, and total and unread message counts. " +
			"If counts are null for a selectable folder, use get_folder_status.",
		Annotations: &sdk.ToolAnnotations{ReadOnlyHint: true},
	}, t.listFolders)
}

type folderList struct {
	Folders []imap.Folder `json:"folders"`
}

func (t tools) listFolders(ctx context.Context, req *sdk.CallToolRequest, _ struct{}) (*sdk.CallToolResult, folderList, error) {
	folders, err := t.mail.ListFolders(ctx)
	if err != nil {
		return t.toolError(ctx, req.Params.Name, err), folderList{}, nil
	}
	return nil, folderList{Folders: folders}, nil
}
