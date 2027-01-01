# Architecture

Keep `cmd/imap-mcp` limited to configuration and application wiring.
Manage IMAP operations and the connection lifecycle in `internal/imap`.

Keep each tool's registration, metadata, MCP-specific types and handler
in `internal/mcp/<tool>.go`, with tests in `<tool>_test.go`.
Keep shared MCP test helpers in `server_test.go`.

Reuse IMAP types until MCP representations diverge. Then migrate all
tools together to dedicated input and output DTOs in `internal/mcp`.

# Documentation

Keep the README focused on goals, setup and operation. Document tool
behavior in MCP descriptions, package usage in Go doc comments and
release plans in GitHub milestones. Avoid duplicating configuration.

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

Prefix integration tests with `TestIntegration` and skip them in short mode.

Test tools through MCP against Dovecot using `internal/imaptest`.
Assert relevant IMAP command counts. Reuse scripted TLS helpers for
protocol edge cases.

Test new failure paths for correct classification and redaction
in tool responses and logs.

# IMAP behavior

Preserve message flags during read-only operations. Check server capabilities
before using optional extensions. Prefer bulk operations when available to
avoid per-message or per-folder round trips.
