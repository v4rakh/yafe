# README

Reports the latest release of GitLab projects to upda: the project as application, the release's tag as version and a
link to the release as metadata. The latest release is the one with the newest release date. Projects with tags only
and no release are reported as failed.

See [the overview](../README.md) for the setup and the inputs all flows share.

## Inputs

| Input        | Required | Description                                                                            |
| ------------ | -------- | -------------------------------------------------------------------------------------- |
| `repos`      | ✅ Yes   | Project paths separated by spaces, e.g. `gitlab-org/gitlab-runner fdroid/fdroidclient` |
| `gitlab_url` | No       | Base URL of the instance, by default `https://gitlab.com`                              |

Releases don't depend on the host, so set `host`, e.g. to `gitlab`, or turn on _ignore host_ in the webhook. Otherwise
two yafe instances watching the same project create two updates.

## Secrets

| Secret         | Required | Description                                                                             |
| -------------- | -------- | --------------------------------------------------------------------------------------- |
| `gitlab-token` | No       | Personal, group or project access token with the scope `read_api`, for private projects |

## Requirements

- Network access to the instance.
- No extra paths with the [step sandbox](../../../Configuration.md#step-sandbox).

A daily schedule is enough.
