# README

Runs [diun](https://crazymax.dev/diun/) once and reports new and updated images to upda. diun remembers the images it
has seen in its database and reports only changes, so the first run reports nothing. Without a `config`, it watches
all containers of the local Docker.

Compared with [container-images](../container-images), diun also finds newer tags, reads private registries and has
more providers, such as Swarm, Kubernetes or a file of images. These are set in its own configuration file.

See [the overview](../README.md) for the setup and the inputs all flows share, but create the webhook in upda with type
_diun_ instead of _generic_. diun sends the host name itself, so the input `host` has no effect; use _ignore host_ in
the webhook to replace it.

## Inputs

| Input     | Required | Description                                                                            |
| --------- | -------- | -------------------------------------------------------------------------------------- |
| `config`  | No       | Path to a [diun configuration file](https://crazymax.dev/diun/config/), see below      |
| `db_path` | No       | Path to diun's database, by default `~/.local/state/yafe-diun/diun.db` of yafe's user  |

The flow sets the database and the webhook to upda itself. A configuration file must not set `watch.schedule`,
otherwise diun keeps running until the step's timeout of 30 minutes stops it, nor `notif`, which would report twice.
Without a configuration file, the flow enables the Docker provider for all containers.

## Requirements

- The `diun` command on the `PATH` of yafe, e.g. from the [releases](https://github.com/crazy-max/diun/releases) or
  the package of the distribution.
- Access to the providers, e.g. the Docker socket for the Docker provider. yafe's user in the `docker` group **is
  equivalent to root**: anyone who can change a flow in yafe can then take over the host. Only use it if every yafe
  user with `flows:write` is trusted with root. For rootless Podman, set the provider's endpoint to the socket of yafe's
  user in the configuration file.
- Network access to the registries of the images.
- A database which persists between runs, otherwise diun reports nothing. With the
  [step sandbox](../../../Configuration.md#step-sandbox), add its directory to `YAFE_STEP_SANDBOX_RW_PATHS`.
- Port `42286` on `127.0.0.1` free while the flow runs, for diun's API.

A schedule every few hours is enough.
