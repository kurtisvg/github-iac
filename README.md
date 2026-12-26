# GitHub IAC

`gh-iac` is a Go CLI that manages a GitHub repository from `.github/config.yaml`
inside that repository.

## Setup

Commands that talk to GitHub read these environment variables:

- `GITHUB_TOKEN` — required GitHub token for API authentication.
- `GITHUB_REPOSITORY` — optional default `owner/name` (overridden by `--repo`).

## Usage

Validate `.github/config.yaml`:

```sh
gh-iac lint
```

Preview changes against GitHub:

```sh
gh-iac plan --repo owner/name
```

## Development

See [DEVELOPMENT.md](DEVELOPMENT.md) for setup, run, build, lint, test, and layout details.
