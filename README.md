# GitHub IAC

`gh-iac` manages a GitHub repository's settings, Actions workflow permissions, labels,
and branch rulesets from `.github/config.yaml` inside that repository. It's designed to
run from a GitHub action, and only manage settings which are appropriate to be stored in
the repo itself.

## Contents

- [Quick Start](#quick-start)
- [CLI Reference](#cli-reference)
- [Token Permissions](#token-permissions)
- [GitHub Actions Setup](#github-actions-setup)
- [Development](#development)

## Quick Start

### Install

Download a release binary from
[Releases](https://github.com/kurtisvg/github-iac/releases) (Linux, macOS, and Windows
on `amd64` and `arm64`):

```sh
VERSION=0.1.0
OS=linux   # linux | darwin | windows
ARCH=amd64 # amd64 | arm64

curl -fsSL -o gh-iac \
  "https://github.com/kurtisvg/github-iac/releases/download/v${VERSION}/gh-iac_${VERSION}_${OS}_${ARCH}"
chmod +x gh-iac
mv gh-iac ~/.local/bin/gh-iac
```

For CI usage, see [GitHub Actions Setup](#github-actions-setup).

### Export, plan, and apply

Set `GITHUB_TOKEN` (see [Token Permissions](#token-permissions)) and `GITHUB_REPOSITORY`
(or pass `--repo owner/name`), then export your live settings to `.github/config.yaml`
and preview changes:

```sh
export GITHUB_TOKEN="$(gh auth token)"
export GITHUB_REPOSITORY="owner/name" # optional; overridden by --repo

gh-iac export > .github/config.yaml
gh-iac lint
gh-iac plan
```

See [`.github/config.yaml`](.github/config.yaml) for a working example.

- Omitted fields and sections stay unmanaged.
- When `labels` or `rulesets` is present, unlisted entries are removed (an empty setting
  such as `{}` removes all).
- `gh-iac export` skips sections your token or plan cannot read and errors on
  unsupported ruleset features.

Review the `plan` output, then apply changes:

```sh
gh-iac apply
```

## CLI Reference

```text
gh-iac export [--repo owner/name]
gh-iac lint   [--config path] [--dangerous-skip-owners-check]
gh-iac plan   [--config path] [--repo owner/name] [--dangerous-skip-owners-check]
gh-iac apply  [--config path] [--repo owner/name] [--dangerous-skip-owners-check]
gh-iac --version
```

**Flags**

- `--config <path>`: Path to config file (default: `.github/config.yaml`).
- `--repo <owner/name>`: Target repository (overrides `GITHUB_REPOSITORY`).
- `--dangerous-skip-owners-check`: Bypass the `CODEOWNERS` check (runs only in GitHub
  Actions; see [Step 3](#3-bootstrap-githubconfigyaml-and-codeowners)).

**Environment variables**

- `GITHUB_TOKEN`: Required API token for `export`, `plan`, and `apply` (use
  `gh auth token`, a
  [fine-grained PAT](https://docs.github.com/en/authentication/keeping-your-account-and-data-secure/managing-your-personal-access-tokens#creating-a-fine-grained-personal-access-token),
  or a [GitHub App token](#1-create-and-install-a-github-app)).
- `GITHUB_REPOSITORY`: Default `owner/name` when `--repo` is omitted.

## Token Permissions

The default GitHub Actions `GITHUB_TOKEN` cannot write repository settings. Grant these
repository permissions for the sections you manage to your GitHub App (CI) or
fine-grained PAT (local); with `gh auth token`, repository admin access covers all
sections:

| Config section                          | `export` / `plan`                | `apply`                          |
| :-------------------------------------- | :------------------------------- | :------------------------------- |
| `repository` *(except `pull_requests`)* | `Metadata: Read-only`            | `Administration: Read and write` |
| `repository.pull_requests`, `rulesets`  | `Administration: Read and write` | `Administration: Read and write` |
| `actions`                               | `Administration: Read-only`      | `Administration: Read and write` |
| `labels`                                | `Issues: Read-only`              | `Issues: Read and write`         |

## GitHub Actions Setup

Managing repository settings requires broad permissions (`Administration: Read
and write` can change rulesets, add deploy keys, or delete a repository).
Rather than trusting a third-party app or a long-lived PAT, we recommend
creating your own GitHub App. It mints short-lived, repository-scoped tokens
for each workflow run and is not tied to a personal account.

The App's private key can mint tokens for every repository where you install
it. Store `APP_PRIVATE_KEY` in a GitHub Environment restricted to your default
branch, never as a repository secret. Any commit merged to that branch can run
the apply workflow, so require `CODEOWNERS` review to protect
`.github/config.yaml` and the workflow files. By default, `gh-iac` refuses to
run in GitHub Actions unless a `CODEOWNERS` file covers those files.

### 1. Create and install a GitHub App

1. Open **Settings → Developer settings → GitHub Apps → New GitHub App** (or your
   organization's **Settings → Developer settings → GitHub Apps**).
2. Enter a **GitHub App name** and **Homepage URL**.
3. Under **Webhook**, uncheck **Active**.
4. Under **Repository permissions**, grant only:
   - **Administration:** `Read and write`
   - **Issues:** `Read and write` *(optional; omit if you do not manage `labels`)*
   - **Metadata:** `Read-only` *(selected automatically by GitHub)*
   - Leave all other permissions (`Contents`, `Workflows`, `Secrets`, `Actions`, and so
     on) set to `No access`.
5. Under **Where can this GitHub App be installed?**, choose **Only on this account**,
   then create the App.
6. Copy the **Client ID** from the App's **General** page.
7. Under **Private keys**, click **Generate a private key** to download the `.pem` file.
8. Open **Install App**, select **Only select repositories**, and install the App on the
   repository you want to manage.

### 2. Create a protected GitHub Environment

1. In the target repository, open **Settings → Environments → New environment** and name
   it `gh-iac`.
2. Under **Deployment branches and tags**, select **Selected branches and tags** and add
   a rule matching only your default branch (for example `main`).
3. Add an **Environment variable** named `APP_CLIENT_ID` set to the App's Client ID.
4. Add an **Environment secret** named `APP_PRIVATE_KEY` containing the full contents of
   the downloaded `.pem` file.

### 3. Bootstrap `.github/config.yaml` and `CODEOWNERS`

Create `.github/config.yaml` using
[Export, plan, and apply](#export-plan-and-apply) (stop before `apply`) and
remove any sections you want left unmanaged. See
[`.github/config.yaml`](.github/config.yaml) for an example.

Add [`.github/CODEOWNERS`](.github/CODEOWNERS) (or `CODEOWNERS` /
`docs/CODEOWNERS`). In GitHub Actions, `gh-iac` requires an owner for
`.github/config.yaml`, the running workflow, and `CODEOWNERS` itself. Use
`* @your-handle`, or list those files explicitly:

```text
/.github/config.yaml @your-handle
/.github/CODEOWNERS @your-handle
/.github/workflows/gh-iac-validate.yml @your-handle
/.github/workflows/gh-iac-apply.yml @your-handle
```

Set `require_code_owner_review: true` under `rulesets.<name>.rules.pull_request`
in `.github/config.yaml`, and activate it on GitHub before merging the apply
workflow.

### 4. Add the workflows

Add two workflows to `.github/workflows/`. Pin `kurtisvg/github-iac` to a
release commit SHA so the action installs an attestation-verified binary onto
`PATH`.

- **PR validation ([`.github/workflows/gh-iac-validate.yml`](.github/workflows/gh-iac-validate.yml)):**
  Runs `gh-iac lint` on pull requests with no secrets. Remove its `paths:`
  filter if you add `validate .github/config.yaml` as a required status check,
  or pull requests touching other files will stay blocked.
- **Default-branch apply ([`.github/workflows/gh-iac-apply.yml`](.github/workflows/gh-iac-apply.yml)):**
  Runs on pushes to `main` (change to your default branch if different) and
  `workflow_dispatch`. Uses the `gh-iac` Environment to mint a short-lived,
  repository-scoped App token and runs `gh-iac apply`. Drop
  `permission-issues: write` if your App does not have `Issues` access.

## Development

See [DEVELOPMENT.md](DEVELOPMENT.md) for local build, lint, test, and layout details.