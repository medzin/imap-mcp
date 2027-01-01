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

To run integration tests, start Docker and run `mise run integration`.

## Run locally

Put the IMAP username and password in separate files. The server reads them
at startup and strips trailing line breaks. If the IMAP server sends a
`PREAUTH` greeting, it chooses the mailbox identity and the client skips login.

```sh
IMAP_ADDR=mail.example.org:993 \
IMAP_USERNAME_FILE=/run/secrets/imap_username \
IMAP_PASSWORD_FILE=/run/secrets/imap_password \
go run ./cmd/imap-mcp
```

Connect your MCP client to `http://127.0.0.1:8080/mcp` using Streamable HTTP.

- `MCP_ADDR` overrides the listen address. Keep the endpoint private because
  it has no client authentication.
- `IMAP_TIMEOUT` limits each IMAP operation, including waiting for a connection,
  setup and login. It defaults to `15s`.
- The server opens up to four IMAP connections on demand and keeps up to two
  idle. `IMAP_IDLE_TIMEOUT` sets how long an idle connection stays open
  (default `5m`).
- IMAP uses implicit TLS and verifies the server against the system trust
  store. Set `IMAP_CA_FILE` to use a PEM certificate bundle instead.

## License

[MIT](LICENSE)
