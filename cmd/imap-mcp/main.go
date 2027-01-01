package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/medzin/imap-mcp/internal/config"
	"github.com/medzin/imap-mcp/internal/imap"
	"github.com/medzin/imap-mcp/internal/mcp"
)

const shutdownTimeout = 15 * time.Second

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("Failed to load configuration", "error", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.MCPAddr)
	if err == nil {
		err = serve(ctx, listener, cfg.IMAP)
	}
	if err != nil {
		slog.Error("MCP server failed", "error", serverErrorDetail(err))
		os.Exit(1)
	}
}

func serve(ctx context.Context, listener net.Listener, cfg imap.Config) error {
	mail := imap.New(cfg)
	defer mail.Close()
	server := &http.Server{
		Handler:           mcp.NewHandler(mail),
		ReadHeaderTimeout: 5 * time.Second,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func serverErrorDetail(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "shutdown timed out"
	}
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
