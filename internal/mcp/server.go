package mcp

import (
	"log/slog"
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/medzin/imap-mcp/internal/imap"
)

type tools struct {
	mail   *imap.Client
	logger *slog.Logger
}

func NewHandler(mail *imap.Client) http.Handler {
	server := sdk.NewServer(&sdk.Implementation{Name: "imap-mcp", Version: "dev"}, nil)
	t := tools{mail: mail, logger: slog.Default()}
	server.AddReceivingMiddleware(t.redactArgumentErrors)
	t.registerListFolders(server)
	t.registerGetFolderStatus(server)
	t.registerSearchMessages(server)

	mux := http.NewServeMux()
	mux.Handle("/mcp", sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server {
		return server
	}, &sdk.StreamableHTTPOptions{
		Stateless:                    true,
		PropagateRequestCancellation: true,
	}))
	return mux
}
