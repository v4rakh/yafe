# README

Ready-made flows which report updates to [upda](https://git.myservermanager.com/varakh/upda). Unlike
[the examples](../../examples), which show one keyword each, these are meant to be scheduled as they are.

| Flow                                   | Reports                                                   |
| -------------------------------------- | --------------------------------------------------------- |
| [github-releases](./github-releases)   | the latest release of GitHub repositories                 |
| [forgejo-releases](./forgejo-releases) | the latest release of repositories on Forgejo or Gitea    |
| [gitlab-releases](./gitlab-releases)   | the latest release of GitLab projects                     |
| [os-packages](./os-packages)           | pending package updates of the host, with apt, dnf or apk |
| [container-images](./container-images) | running containers whose tag points to a newer image      |
| [diun](./diun)                         | new and updated images, found by a single run of diun     |

Each flow's README lists what it needs on the host.

## Requirements of all flows

- `bash`, `curl` and `jq` on the `PATH` of yafe. The flows check this before their first step.
- `yafe serve` with the [secret store](../../../README.md#secret-store), because the flows read the webhook token from
  it. `yafe run` can't use stored secrets.

## Setup

1. In upda, create a webhook of type _generic_ and note its ID and token. One webhook can serve all flows; its label
   becomes the provider of every update they report.
2. In yafe, add the flows from their `flow.yaml`.
3. Store the token as secret `upda-webhook-token` and grant it to the flows. The release flows take an optional
   token for private repositories, see their README.
4. Schedule each flow with its inputs. Each flow's README suggests a schedule.

## Inputs of all flows

| Input        | Required | Description                                                         |
| ------------ | -------- | ------------------------------------------------------------------- |
| `upda_url`   | ✅ Yes   | Base URL of upda, e.g. `https://upda.example.com`                   |
| `webhook_id` | ✅ Yes   | ID of the generic webhook                                           |
| `host`       | No       | Host of the reported updates, by default the host name yafe runs on |

The flows report on every run. upda ignores a report which repeats the version and metadata it already tracks, so
scheduling them often only costs requests. A flow which can't check or report one item goes on with the others and
fails at the end.
