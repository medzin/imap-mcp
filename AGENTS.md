# Architecture

Keep `cmd/imap-mcp` limited to configuration and application wiring.
Manage IMAP operations and the connection lifecycle in `internal/imap`.
Register MCP tools and handle requests in `internal/mcp`.

# Error handling and logging

Preserve the error chain. Return errors directly or wrap them with
`fmt.Errorf` and `%w` to add context.

Classify IMAP failures in `internal/imap`. At the MCP boundary, translate
them into safe client-facing messages and log each failure once with
`log/slog`. Keep credentials, raw server responses, and email content out
of logs and tool errors.

Use `defer errutil.Ignore(f.Close)` when intentionally discarding a deferred
cleanup error.

# Testing

Prefix integration test names with `TestIntegration` and ensure they skip
in short mode. Reuse `internal/imaptest` for tests that need a real IMAP server.

# IMAP behavior

Preserve message flags during read-only operations. Check server capabilities
before using optional extensions. Prefer bulk operations when available to
avoid per-message or per-folder round trips.
