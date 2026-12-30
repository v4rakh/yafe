# README

Reports the latest release of GitHub repositories to upda: the repository as application, the release's tag as
version and a link to the release as metadata. Repositories with tags only and no release are reported as failed.

See [the overview](../README.md) for the setup and the inputs all flows share.

## Inputs

| Input        | Required | Description                                                                 |
| ------------ | -------- | --------------------------------------------------------------------------- |
| `repos`      | ✅ Yes   | Repositories separated by spaces, e.g. `crazy-max/diun containrrr/shoutrrr` |
| `github_api` | No       | API URL, by default `https://api.github.com`, e.g. for GitHub Enterprise    |

Releases don't depend on the host, so set `host`, e.g. to `github`, or turn on _ignore host_ in the webhook. Otherwise
two yafe instances watching the same repository create two updates.

## Secrets

| Secret         | Required | Description                                                         |
| -------------- | -------- | ------------------------------------------------------------------- |
| `github-token` | No       | Fine-grained personal access token, read-only access to _Contents_  |

Without a token, the flow sees public repositories only, and GitHub allows 60 requests per hour. The flow sends one
per repository and run, so a daily schedule covers dozens of repositories. With a token, it sees private ones too, and
GitHub allows 5000 requests per hour.

## Requirements

- Network access to `api.github.com`.
- No extra paths with the [step sandbox](../../../Configuration.md#step-sandbox).
