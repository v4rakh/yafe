# README

Reports the latest release of repositories on a Forgejo or Gitea instance to upda: the repository as application, the
release's tag as version and a link to the release as metadata. Repositories with tags only and no release are reported
as failed.

See [the overview](../README.md) for the setup and the inputs all flows share.

## Inputs

| Input         | Required | Description                                                             |
| ------------- | -------- | ----------------------------------------------------------------------- |
| `forgejo_url` | ✅ Yes   | Base URL of the instance, e.g. `https://codeberg.org`                   |
| `repos`       | ✅ Yes   | Repositories separated by spaces, e.g. `forgejo/forgejo forgejo/runner` |

Releases don't depend on the host, so set `host`, e.g. to `codeberg`, or turn on _ignore host_ in the webhook.
Otherwise two yafe instances watching the same repository create two updates.

## Secrets

| Secret          | Required | Description                                                             |
| --------------- | -------- | ----------------------------------------------------------------------- |
| `forgejo-token` | No       | Access token with the scope `read:repository`, for private repositories |

## Requirements

- Network access to the instance.
- No extra paths with the [step sandbox](../../../Configuration.md#step-sandbox).

A daily schedule is enough.
