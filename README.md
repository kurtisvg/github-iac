# GitHub IAC

`gh-iac` manages a GitHub repository's settings from `.github/config.yaml` inside that
repository.

## Setup

### On your repo (GitHub Actions)

Pin `kurtisvg/github-iac` to a release commit SHA to install a verified `gh-iac` binary
onto `PATH` (Linux, macOS, and Windows on `amd64` and `arm64`):

```yaml
# Pull requests (no secrets)
- uses: kurtisvg/github-iac@<sha> # v0.1.0
- run: gh-iac lint

# Main branch
- uses: kurtisvg/github-iac@<sha> # v0.1.0
- run: gh-iac apply
  env:
    GITHUB_TOKEN: ${{ steps.app-token.outputs.token }}
```

In GitHub Actions, `lint`, `plan`, and `apply` require `CODEOWNERS` coverage for the
active config file, the running workflow (`GITHUB_WORKFLOW_REF`), and the active
`CODEOWNERS` file itself (pass `--dangerous-skip-owners-check` to bypass).

### On your local machine

<details open>
<summary>Install binary (Linux, macOS, Windows)</summary>

Download a binary from [Releases](https://github.com/kurtisvg/github-iac/releases):

```sh
VERSION=0.1.0
OS=linux   # linux | darwin | windows
ARCH=amd64 # amd64 | arm64

curl -fsSL -o gh-iac \
  "https://github.com/kurtisvg/github-iac/releases/download/v${VERSION}/gh-iac_${VERSION}_${OS}_${ARCH}"
chmod +x gh-iac
mv gh-iac ~/.local/bin/gh-iac
```

</details>

## Usage

Set `GITHUB_TOKEN` (and optionally `GITHUB_REPOSITORY`) before running commands
that call GitHub:

```sh
export GITHUB_TOKEN="$(gh auth token)" # or a GitHub PAT
export GITHUB_REPOSITORY="owner/name"  # optional, overridden by --repo
```

Required token permissions (the default Actions `GITHUB_TOKEN` cannot write
repository settings):
- `Administration`: `Read-only` for Actions `export` and `plan`.
  `Read and write` for pull request merge settings, rulesets, and `apply`.
- `Issues`: `Read-only` for label `export` and `plan`. `Read and write` to
  `apply` labels.

```sh
gh-iac export   # write live settings as YAML
gh-iac lint     # validate .github/config.yaml offline
gh-iac plan     # preview changes against GitHub
gh-iac apply    # apply changes to GitHub
```

Omitted fields stay unmanaged. When `labels` or `rulesets` is present, `gh-iac`
prunes unlisted entries (`{}` removes all entries).

## Development

See [DEVELOPMENT.md](DEVELOPMENT.md) for local build, lint, test, and layout details.
