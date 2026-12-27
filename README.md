# GitHub IAC

`gh-iac` is a Go CLI that manages a GitHub repository from `.github/config.yaml`
inside that repository.

## Setup

Commands that talk to GitHub read these environment variables:

- `GITHUB_TOKEN` — required GitHub token for API authentication (`Administration: Read-only` enables Actions `plan`/`export`; `Administration: Read and write` is required for pull request merge settings and `apply`; the default Actions `GITHUB_TOKEN` cannot write repository settings).
- `GITHUB_REPOSITORY` — optional default `owner/name` (overridden by `--repo`).

## Usage

Start by exporting your repository's live settings as YAML (omitted fields stay unmanaged):

```sh
gh-iac export --repo owner/name
```

Validate `.github/config.yaml`:

```sh
gh-iac lint
```

Preview changes against GitHub:

```sh
gh-iac plan --repo owner/name
```

Apply changes to GitHub:

```sh
gh-iac apply --repo owner/name
```

## Development

See [DEVELOPMENT.md](DEVELOPMENT.md) for setup, run, build, lint, test, and layout details.
