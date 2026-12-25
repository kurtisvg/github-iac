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

## Layout

```text
.
├── main.go               Entry point that delegates to cmd.Execute()
├── cmd/                  CLI commands, flags, I/O wiring, and exit codes
└── internal/
    └── version/          Application version embedded from version.txt
```
