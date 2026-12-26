# Development

## Setup

Install [Go 1.27.4 or newer](https://go.dev/doc/install).

## Run

Run the CLI directly without building a binary:

```sh
go run . --version
```

## Build

Build the `gh-iac` binary:

```sh
go build -o gh-iac .
```

## Lint

Run [`golangci-lint`](https://golangci-lint.run/) using `.golangci.yml`:

```sh
golangci-lint run
```

Verify module files stay tidy:

```sh
go mod tidy -diff
```

## Test

Run the test suite with the race detector:

```sh
go test -race ./...
```

Check statement coverage (CI enforces `>=98%`):

```sh
go test -race -cover ./...
```

## Layout

```text
.
├── main.go               Entry point that delegates to cmd.Execute()
├── cmd/                  CLI commands, flags, I/O wiring, and exit codes
└── internal/
    ├── config/           YAML config loading and validation
    ├── github/           GitHub REST client
    └── version/          Application version embedded from version.txt
```
