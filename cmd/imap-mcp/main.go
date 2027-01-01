package main

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"syscall"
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
		slog.Error("MCP server failed", "error", serverErrorDetail(err))
		os.Exit(1)
	}
}

func serverErrorDetail(err error) string {
	// Listener errors can echo credentials accidentally supplied in MCP_ADDR.
	if addr, ok := errors.AsType[*net.AddrError](err); ok && addr.Err == "invalid port" {
		return "invalid port in MCP_ADDR"
	}
	if dns, ok := errors.AsType[*net.DNSError](err); ok {
		if dns.Err == "unknown port" {
			return "unknown port in MCP_ADDR"
		}
		if dns.IsNotFound {
			return "MCP_ADDR host not found"
		}
		return "MCP_ADDR lookup failed"
	}
	if errno, ok := errors.AsType[syscall.Errno](err); ok {
		return errno.Error()
	}
	return "check MCP_ADDR"
}
