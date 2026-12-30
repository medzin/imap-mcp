# imap-mcp

A lightweight, self-hosted [Model Context Protocol](https://modelcontextprotocol.io/)
server for connecting one IMAP account to an AI agent in a home lab.

[Project milestones](https://github.com/medzin/imap-mcp/milestones)

## Goals

- **Simple setup.** Run one container with your IMAP settings and connect
  your agent without setting up a database or syncing the mailbox.
- **Fast searches.** Search directly on the IMAP server and fetch message
  bodies and attachments only when the agent requests them.
- **Safe defaults.** Keep the MCP endpoint private by default, verify the
  mail server's TLS certificate, and preserve message flags when reading mail.
- **Reliable access.** Recover from dropped IMAP connections automatically
  and time out stalled requests.
- **Easy monitoring.** Use health checks, Prometheus metrics, and structured
  logs to distinguish server failures from mailbox connection problems
  without exposing credentials or email content.

## Development

Install [mise](https://mise.jdx.dev/), then run these commands from the repository root.

```sh
mise trust
mise install
mise run check
```

## License

[MIT](LICENSE)
