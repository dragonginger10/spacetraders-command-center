# SpaceTraders Command Center

A self-hosted dashboard and automation server for [SpaceTraders](https://spacetraders.io), written in Go. It is one binary (`stcc`) with an embedded web interface. Status: early development. This release covers first-run setup and showing your agent's callsign and credits.

## How it works

On first visit you paste your SpaceTraders account token. The server registers a new agent (or adopts an existing one if you also paste its agent token) and then shows the agent's callsign and credits. Every call to the SpaceTraders API goes through one rate-limited dispatcher (2 requests per second, burst 2, by default).

## Token model

- Tokens are entered in the web UI. They are never put in a config file or on the command line.
- Tokens are encrypted with AES-256-GCM and stored in the SQLite database. The key is a random file, `secret.key`, created on first start with mode 0600.
- Tokens stay on the server. They are never sent to the browser, never written to logs, and never shown in error messages.
- If the key file cannot be read, the app still starts. It shows a banner on `/setup`, disables the form, and does not touch the file.

**Limit:** this protects the tokens in backups and copies of the database. It does not protect them from root on the host, because root can read both the key file and the database.

## Running

```sh
nix develop            # dev shell with Go, sqlc, golangci-lint, just
just run               # runs with --auth-disabled, data in ./data
just test              # go test ./...
just lint              # golangci-lint run ./...
nix flake check -L     # tests and lint, as CI runs them
nix build              # ./result/bin/stcc
```

`just run` serves on `http://127.0.0.1:8080`. `--auth-disabled` trusts every request, so use it only for local development.

## Configuration

Flags override `STCC_*` environment variables, which override defaults. `stcc --help` prints the same list.

| Flag | Environment | Default | Meaning |
| --- | --- | --- | --- |
| `--listen` | `STCC_LISTEN` | `127.0.0.1:8080` | Listen address |
| `--data-dir` | `STCC_DATA_DIR` | `data` | Data directory |
| `--db` | `STCC_DB` | `<data-dir>/stcc.db` | SQLite database path |
| `--key-file` | `STCC_KEY_FILE` | `<data-dir>/secret.key` | Token encryption key file |
| `--auth-header` | `STCC_AUTH_HEADER` | `Remote-User` | Header the auth proxy sets |
| `--auth-disabled` | `STCC_AUTH_DISABLED` | `false` | Trust every request (development only) |
| `--api-base` | `STCC_API_BASE` | `https://api.spacetraders.io/v2` | SpaceTraders API base URL |
| `--rate` | `STCC_RATE` | `2` | API requests per second |
| `--burst` | `STCC_BURST` | `2` | API request burst size |
| `--log-level` | `STCC_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

## Deployment behind Traefik and Authelia

The server does no login of its own. It trusts a header set by your auth proxy and answers 401 to any request without it.

- Configure Traefik's Authelia forward-auth middleware so that it passes the user name in `Remote-User`, or set `--auth-header` to the header you use.
- Do not publish the port directly. Listen on loopback or an internal network that only Traefik can reach.
- Serve it at the root of its own subdomain (for example `stcc.example.com`). Links are absolute paths, so a sub-path prefix is not supported.
- POST requests from another origin are rejected, so a logged-in browser session cannot be used by another site.

## License

MIT. See `LICENSE`.
