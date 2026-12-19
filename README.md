# SpaceTraders Command Center

A self-hosted dashboard and automation server for [SpaceTraders](https://spacetraders.io), written in Go.

- The SpaceTraders agent token is entered in the web UI at first launch and kept on the server only. It is never sent to the browser.
- Built and packaged with Nix: `nix develop` for the dev shell.

Status: early development.

## Development

```sh
nix develop            # dev shell with Go, sqlc, golangci-lint, just
just test              # go test ./...
just lint              # golangci-lint run ./...
just run               # run with auth disabled, data in ./data
nix flake check -L     # tests and lint, as CI runs them
nix build              # ./result/bin/stcc
```

Configuration comes from flags, then `STCC_*` environment variables, then defaults. Run `stcc --help` for the flag list.

Licensed under the MIT License.
