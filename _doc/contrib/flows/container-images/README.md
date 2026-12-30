# README

Reports running containers whose image tag points to a newer image in its registry to upda: the image as application,
the tag as version and the digest of the newer image as metadata. Each new image for the same tag changes the metadata,
so upda reopens the update. Containers which are up to date are not reported, nor are containers started from a digest
or an image ID, because they have no tag to follow.

The flow compares digests only. It doesn't look for newer tags, e.g. `1.28` while `1.27` runs.

See [the overview](../README.md) for the setup and the inputs all flows share.

## Inputs

| Input     | Required | Description                                                                     |
| --------- | -------- | ------------------------------------------------------------------------------- |
| `runtime` | No       | `docker` or `podman`, by default `docker` if it is on the `PATH`, else `podman` |

## Requirements

- The `docker` or `podman` command, allowed to list containers and inspect images:
  - Docker: yafe's user in the `docker` group. **This is equivalent to root**: anyone who can change a flow in yafe can
    then take over the host. Only use it if every yafe user with `flows:write` is trusted with root.
  - Podman: runs rootless as yafe's user, but then only sees that user's containers.
- Network access to the registries of the images. Docker Hub is reached at `registry-1.docker.io`, registries on
  `localhost` or `127.*` over plain HTTP.
- Public images: the flow pulls anonymous tokens only, so images of private registries are reported as failed. It sends
  `HEAD` requests, which Docker Hub doesn't count as pulls.
- With the [step sandbox](../../../Configuration.md#step-sandbox), access to the Docker or Podman socket.

A schedule every few hours is enough.
