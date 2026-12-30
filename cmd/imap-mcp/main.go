package main

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/medzin/imap-mcp/internal/config"
	"github.com/medzin/imap-mcp/internal/imap"
	"github.com/medzin/imap-mcp/internal/mcp"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("Failed to load configuration", "error", err)
		os.Exit(1)
	}
	server := &http.Server{
		Addr:              cfg.MCPAddr,
		Handler:           mcp.NewHandler(imap.New(cfg.IMAP)),
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := server.ListenAndServe(); err != nil {
		slog.Error("MCP server failed", "error", err)
		os.Exit(1)
	}
}
