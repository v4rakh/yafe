# Deployment

_yafe_ is a single binary which embeds its web interface. Besides binaries for Linux, macOS and FreeBSD, it is
published as container image and Helm chart, and as Nix flake with a NixOS module.

## Container

Run with default settings (HTTP on port 8080, no auth):

```shell
docker run -d -p 8080:8080 -v yafe-data:/data git.myservermanager.com/varakh/yafe
```

The volume keeps flows, jobs, schedules, API keys, secrets and cached tool downloads (`/data/tools`).

**Docker Compose with authentication:**

```yaml
services:
    yafe:
        image: git.myservermanager.com/varakh/yafe
        ports:
            - "8080:8080"
        volumes:
            - yafe-data:/data
        environment:
            - YAFE_AUTH_HTTP=true
            - YAFE_AUTH_USER=admin
            - YAFE_AUTH_KEY=$$2a$$10$$... # bcrypt hash (escape $ with $$)
            - YAFE_AUTH_ROLE=jobs:read,jobs:write,flows:read,flows:write,schedules:read,schedules:write,keys:read,keys:write,secrets:read,secrets:use,secrets:write
            - YAFE_CLEANUP_DONE=24h
            - YAFE_CLEANUP_FAILED=168h

volumes:
    yafe-data:
```

**Using an auth file:**

```yaml
services:
    yafe:
        image: git.myservermanager.com/varakh/yafe
        ports:
            - "8080:8080"
        volumes:
            - yafe-data:/data
            - ./auth:/etc/yafe/auth:ro
        environment:
            - YAFE_AUTH_HTTP=true
            - YAFE_AUTH_FILE=/etc/yafe/auth

volumes:
    yafe-data:
```

**Single instance:** yafe keeps its state in plain files and expects to be the only process using its data
directory. Do not run several daemons on the same directory, also not on a shared network volume. Use
`YAFE_WORKERS` to run several jobs at the same time instead.

If yafe stops without finishing its running jobs (crash, `kill -9`, lost node), it marks them as failed on the next
start. It does not run them again, because steps may not be safe to repeat.

## Kubernetes

yafe publishes a Helm chart with every release. It runs one pod with a `PersistentVolumeClaim` for `/data`.

```shell
helm repo add yafe https://git.myservermanager.com/api/packages/varakh/helm
helm show values yafe/yafe > values.yaml
helm install yafe yafe/yafe -f values.yaml
```

The chart takes the [configuration](./Configuration.md) of yafe as environment variables: plain ones in `env`, secret ones
in `secretEnv` or in an `existingSecret` whose keys are the variable names.

By default, the chart enables [API keys](./Configuration.md#authentication) and the [secret store](./Usage.md#secret-store) with a user `admin`
who has every role. It refuses to render without `secretEnv.YAFE_SECRETS_KEY` and `secretEnv.YAFE_AUTH_KEY`, unless
`existingSecret` is set. Keep the key, yafe doesn't start with another one:

```shell
cat > secrets.yaml <<EOF
secretEnv:
  YAFE_SECRETS_KEY: $(openssl rand -base64 32)
  YAFE_AUTH_KEY: '$(yafe auth hash)'
EOF
helm install yafe yafe/yafe -f values.yaml -f secrets.yaml
```

Set `authFile.users` to the content of an [auth file](./Configuration.md#authentication), or `authFile.existingSecret` to a Secret with
it in the key `auth`, and `env.YAFE_AUTH_USER` to `null`. Changes to it apply without a restart, once Kubernetes
updated the mounted Secret. For single sign-on, set the `YAFE_AUTH_OIDC_*` variables in `env`.

As a [single instance](#container), yafe runs as at most one replica, and the chart refuses more. Its `Recreate`
strategy stops the old pod before the new one starts, and the `ReadWriteOncePod` volume keeps a second pod off it. Use
`ReadWriteOnce` where the storage lacks `ReadWriteOncePod`. On `SIGTERM` yafe stops running steps and marks their jobs
as failed. The volume is kept when the chart is uninstalled, `persistence.existingClaim` uses one of your own.

[`chart/examples/oidc.yaml`](../chart/examples/oidc.yaml) shows OIDC login and an ingress,
[`chart/examples/auth-file.yaml`](../chart/examples/auth-file.yaml) an auth file.

## Native deployment

Download the binary for your operating system from the
[releases](https://git.myservermanager.com/varakh/yafe/releases), check it against the release's `SHA256SUMS`, make it
executable, e.g., with `chmod +x yafe`, and start the daemon with `yafe serve`. See [Usage](./Usage.md) for running
flows and [Configuration](./Configuration.md) for its options.

### Nix

Add yafe as **Nix flakes** input:

```nix
# flake.nix
{
    inputs.yafe.url = "git+https://git.myservermanager.com/varakh/yafe?ref=refs/tags/0.1.1";
}
```

There's a NixOS module which you can use. For available properties, see `nix/module.nix`. Here's a minimal example:

```nix
services.yafe = {
  enable = true;
  extraPackages = [
    bash
    curl
    jq
  ];
  environment = {
    # ...
  };
  environmentFiles = [
    # ..., e.g., config.sops.yafe-env.path
  ];
};
```
