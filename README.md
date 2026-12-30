# README

YaFE (**Y**et **a**nother **F**low **E**ngine) - a lightweight **Go-based workflow engine** that executes steps defined
in simple YAML files. Ideal for small CI/CD, deployment scripts, and other automation tasks.

It's a single binary and features a full web interface.

The main git repository is hosted at
[https://git.myservermanager.com/varakh/yafe](https://git.myservermanager.com/varakh/yafe). Other repositories are
mirrors and pull requests, issues, and planning are managed there.

## Install

You can either **download the binary** for your operating system, use the provided **docker image** (see [container
usage](#container)) or **Helm chart** (see [Kubernetes](#kubernetes)), or add yafe as **Nix flakes** input.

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

## Usage

### Direct Execution

Create your flow `myflow.yaml`

```yaml
runs-on: host
steps:
    - cmd: echo "Flow execution works!"
      kind: shell
```

Then, run it with `yafe run myflow.yaml`. Steps run like jobs of the daemon: without input from the terminal, with
secrets masked in their output.

### Daemon Mode

Start the daemon to manage flows and jobs via CLI or REST API:

```shell
yafe serve
```

Then open the web interface at [http://127.0.0.1:8080](http://127.0.0.1:8080). Released binaries and the image include
it. Built from source, only `make build` includes it, a plain `go build` doesn't.

The daemon listens on HTTP (`127.0.0.1:8080`) by default. The Unix socket (`$XDG_RUNTIME_DIR/yafe/yafe.sock`) is off
unless `YAFE_SOCKET_ENABLED` is set, because without `YAFE_AUTH_SOCKET` any process of the same user, steps included,
can use the full API through it. Clients use the socket if a daemon listens on it, and `http://127.0.0.1:8080`
otherwise. Only one daemon can use a queue directory, a second one exits.

Clients run against a started daemon. These can be specified with respective command-line options or with environment
variables for client calls.

| Variable       | Command-line argument | Description                                                   |
| -------------- | --------------------- | ------------------------------------------------------------- |
| `YAFE_SOCKET`  | `--socket` or `-S`    | Unix socket path for daemon communication                     |
| `YAFE_HTTP`    | `--http` or `-H`      | HTTP URL for daemon communication                             |
| `YAFE_API_KEY` | `--api-key`           | API key for authentication, only required when daemon uses it |

These will be omitted in the following examples. Remember to provide them to point the client to a yafe instance.

**Managing flows:**

```shell
yafe flows add my-flow path/to/flow.yaml    # Register a flow
yafe flows list                             # List registered flows
yafe flows get my-flow                      # Show flow content
yafe flows rm my-flow                       # Remove a flow
```

**Managing jobs:**

```shell
yafe jobs enqueue my-flow -i key=value   # Queue a job with inputs
yafe jobs list                           # List all jobs
yafe jobs list -s pending -s running     # Filter by status
yafe jobs get <job-id>                   # Show job details
yafe jobs cancel <job-id>                # Stop a pending or running job, marking it as failed
yafe jobs dequeue <job-id>               # Delete a job which is not running
```

**Managing schedules:**

```shell
yafe schedules add my-schedule --flow my-flow --cron "0 * * * *"   # Create hourly schedule
yafe schedules add my-schedule --flow my-flow --interval 5m        # Create interval schedule
yafe schedules list                                                # List all schedules
yafe schedules get my-schedule                                     # Show schedule details
yafe schedules update my-schedule --cron "0 0 * * *"               # Change only what is given
yafe schedules enable my-schedule                                  # Enable a schedule
yafe schedules disable my-schedule                                 # Disable a schedule
yafe schedules rm my-schedule                                      # Delete a schedule
```

Cron expressions have 5 fields, or 6 with seconds first. Intervals are at least `1s`, and continue from the last run
after a restart. A run missed while yafe was stopped starts right away.

**Output format:**

```shell
yafe jobs list --raw    # JSON output (default is human-readable table)
```

### Job Inputs

When enqueueing a job, inputs are passed via `-i key=value` flags (CLI) or the `inputs` field (REST API). Inside flows,
these are available as `YAFE_INPUT_<KEY>` environment variables (uppercase). Keys contain only letters, digits and
underscores, and don't start with a digit:

```shell
yafe jobs enqueue deploy -i environment=prod -i version=1.2.3
```

```yaml
# In your flow deploy.yaml
steps:
    - cmd: echo "Deploying $YAFE_INPUT_VERSION to $YAFE_INPUT_ENVIRONMENT"
      kind: shell
```

### REST API

See [OpenAPI specification](_doc/openapi.yaml) for the full API specification.

### MCP

With `YAFE_MCP_ENABLED=true`, the daemon serves an [MCP](https://modelcontextprotocol.io) server at `/api/v1/mcp`
(streamable HTTP, stateless), so AI agents can work with flows, jobs and schedules. It authenticates like the REST API;
MCP clients send the API key as `Authorization: Bearer`:

```shell
claude mcp add --transport http yafe https://yafe.example.com/api/v1/mcp --header "Authorization: Bearer $KEY"
```

An agent only gets the tools its roles allow:

| Tool                                                                            | Role              |
| ------------------------------------------------------------------------------- | ----------------- |
| `list_flows`, `get_flow`                                                        | `flows:read`      |
| `put_flow`, `delete_flow`, `rename_flow`                                        | `flows:write`     |
| `list_jobs`, `get_job`, `get_job_logs`                                          | `jobs:read`       |
| `run_flow`, `cancel_job`, `delete_job`                                          | `jobs:write`      |
| `list_schedules`                                                                | `schedules:read`  |
| `create_schedule`, `update_schedule`, `delete_schedule`, `set_schedule_enabled` | `schedules:write` |

Give agents an API key of their own with only the roles they need. Flows run any command on the host, and an agent
which reads job logs or flows may follow instructions planted in them. `run_flow` waits up to `wait_seconds` (at most
300) for the job to finish; keep that below the timeout of a reverse proxy in front of yafe.

## YAML Schema Reference

This outlines the full specification of a flow and which keywords you can use in your YAML file. Flows with other
keywords are rejected, so a typo doesn't silently turn off what it was meant to configure.

See [examples](#examples) for complete flows.

### Top-Level Fields

| Field       | Type                       | Required | Default             | Description                                                                            |
| ----------- | -------------------------- | -------- | ------------------- | -------------------------------------------------------------------------------------- |
| `runs-on`   | `string`                   | ✅ Yes   | -                   | Execution environment. Valid: `host`                                                   |
| `steps`     | `array[Step]`              | ✅ Yes   | -                   | Ordered list of executable steps                                                       |
| `state-dir` | `string`                   | No       | `/tmp/yafe-<runID>` | Directory for state and output files. Deleted after the run, unless it already existed |
| `secrets`   | `array[SecretDeclaration]` | No       | `[]`                | Flow-level secrets available to all steps                                              |
| `tools`     | `array[Tool]`              | No       | `[]`                | Tools the steps need, checked or downloaded before the first step                      |

### Tool Fields

| Field     | Type      | Required | Default | Description                                                                                 |
| --------- | --------- | -------- | ------- | ------------------------------------------------------------------------------------------- |
| `name`    | `string`  | ✅ Yes   | -       | Command name. Without `url`, the flow fails unless it is in `PATH`                          |
| `url`     | `string`  | No       | -       | Download URL of the binary or of an archive (`.tar.gz`, `.tgz`, `.tar.bz2`, `.tar`, `.zip`) |
| `path`    | `string`  | No*      | -       | Path of the binary inside the archive. *Required for archives, not allowed otherwise        |
| `sha256`  | `string`  | No       | -       | Expected SHA-256 of the download, in lowercase hex                                          |
| `retries` | `integer` | No       | `1`     | Download attempts, 1s more apart each time                                                  |

Downloaded tools are added to the `PATH` of every step. Each run downloads them into its `state-dir`, unless the
cache below has them. Many projects publish checksums with their releases, otherwise
`curl -sL <url> | sha256sum` prints the `sha256` of a download.

`serve` keeps downloads with a `sha256` in `YAFE_TOOL_CACHE_DIR` and reuses them in all later runs; each run gets its
own copy. Downloads without `sha256` are never cached. `yafe run` only uses a cache when `--tool-cache-dir` or
`YAFE_TOOL_CACHE_DIR` is set. `serve` removes downloads no job used for `YAFE_CLEANUP_TOOLS`. `yafe run` does not, and
a run sharing the directory with `serve` can fail if its download is removed at that moment. Removed downloads are
downloaded again when needed.

A download attempt fails when the server does not answer within a minute, or when it takes longer than
`YAFE_TOOL_TIMEOUT` (or `--tool-timeout`). The next attempt starts if `retries` allows it.

Besides `bash` and coreutils, the container image contains `grep`, `sed`, `awk`, `find`, `xargs`, `diff`, `tar`, `gzip`
and `jq`. It only runs statically linked downloads: it has no `/lib64/ld-linux-x86-64.so.2`, which dynamically linked
binaries from other distributions expect.

### Step Fields

| Field     | Type                       | Required | Default | Description                                           |
| --------- | -------------------------- | -------- | ------- | ----------------------------------------------------- |
| `kind`    | `string`                   | ✅ Yes   | -       | Step type. Valid: `shell`                             |
| `cmd`     | `string`                   | ✅ Yes   | -       | Single or multi-line command to execute               |
| `name`    | `string`                   | No*      | -       | Unique step identifier. *Required if using `outputs`  |
| `shell`   | `string`                   | No       | `bash`  | Interpreter on `PATH` which runs `cmd`, e.g. `zsh`    |
| `env`     | `array[string]`            | No       | `[]`    | Environment variables in `KEY=value` format           |
| `outputs` | `array[StepOutput]`        | No       | `[]`    | Declared outputs to capture after execution           |
| `secrets` | `array[SecretDeclaration]` | No       | `[]`    | Step-level secrets (override flow-level if same name) |
| `timeout` | `string`                   | No       | -       | Longest time the step may run, e.g. `15m` or `2h`     |

A step which runs longer than its `timeout` is stopped, and the flow fails. `YAFE_STEP_TIMEOUT` (or `--step-timeout` for
`serve` and `run`) limits every step, also those with a longer `timeout`. See [the
example](_doc/examples/17_step_timeout.yaml).

**Background processes:** A step does not wait for processes it leaves running in the background (`my-command &`), so
later steps can use them. Use `wait` if they must finish first, see [the
example](_doc/examples/15_background_process.yaml).

When a flow ends, yafe stops all processes its steps left running, and kills them after 5 seconds. To keep one running,
detach it and redirect its output (`setsid my-command > /tmp/my.log 2>&1 &`).

### StepOutput Fields

| Field  | Type     | Required | Default | Description                                                  |
| ------ | -------- | -------- | ------- | ------------------------------------------------------------ |
| `name` | `string` | ✅ Yes   | -       | Output identifier for template reference                     |
| `type` | `string` | ✅ Yes   | -       | Output type. Valid: `variable`, `file`                       |
| `path` | `string` | No*      | -       | File path relative to `state-dir`. *Required if `type: file` |

### SecretDeclaration Fields

| Field      | Type           | Required | Default | Description                                  |
| ---------- | -------------- | -------- | ------- | -------------------------------------------- |
| `name`     | `string`       | ✅ Yes   | -       | Secret identifier for template               |
| `from`     | `SecretSource` | ✅ Yes   | -       | Source configuration                         |
| `optional` | `boolean`      | No       | `false` | A missing secret is empty instead of failing |

A secret is missing if its variable isn't set, its file doesn't exist, or it isn't granted to the flow or there is no
[secret store](#secret-store). A secret which exists but can't be read, e.g. a file the sandbox denies, still fails the
flow. See [the example](_doc/examples/18_secrets_optional.yaml).

### SecretSource Fields

| Field   | Type     | Required | Default | Description                                                         |
| ------- | -------- | -------- | ------- | ------------------------------------------------------------------- |
| `env`   | `string` | No*      | -       | Environment variable name. Takes precedence over file               |
| `file`  | `string` | No*      | -       | File path (whitespace trimmed). Fallback if env unset               |
| `store` | `string` | No*      | -       | Name in the [secret store](#secret-store), not combined with others |

*At least one of `env`, `file` or `store` must be specified.

### Template Syntax

Reference outputs and secrets in commands using `${{ }}` syntax:

| Pattern                                | Description                        |
| -------------------------------------- | ---------------------------------- |
| `${{ steps.<name>.outputs.<output> }}` | Reference a previous step's output |
| `${{ secrets.<name> }}`                | Reference a declared secret        |

**Note:** Output references are passed as shell variables, so their values are never run as code. They do not expand
inside single quotes or quoted heredocs (`<<'EOF'`). Do not use them in `eval`, `bash -c "..."` or `ssh host "..."`,
where a second shell would evaluate the value.

**Note:** Secrets are resolved via templates only (not injected as environment variables). Secret values are masked with
`***` in job logs and in the output of `yafe run`, unless a step transforms them first (e.g., with `base64`).

### Environment Variables

| Variable           | Description                                                                |
| ------------------ | -------------------------------------------------------------------------- |
| `YAFE_OUTPUT`      | File path for writing `key=value` outputs (used with `type: variable`)     |
| `YAFE_STATE`       | State directory path for storing files (used with `type: file`)            |
| `YAFE_INPUT_<KEY>` | Job inputs passed via CLI (`-i key=value`) or REST API. Key is uppercased. |

Steps get only these variables from yafe's environment: `PATH`, `HOME`, `USER`, `LANG`, `LC_ALL`, `TZ`, `TMPDIR` and
`SSL_CERT_FILE`. Others, including yafe's own configuration, are left out. `YAFE_STEP_ENV` (or `--step-env` for `serve`
and `run`) replaces this list, for example `YAFE_STEP_ENV=PATH,HOME,HTTPS_PROXY`. A step's own `env` and the variables
above are always set. To give a step a secret from yafe's environment, declare it as a secret with `from: env`.

### Examples

Each keyword has a complete example in [`_doc/examples`](_doc/examples), such as a
[custom shell](_doc/examples/02_shell_options.yaml), [environment variables](_doc/examples/03_environment.yaml),
[multi-line commands](_doc/examples/04_multiline.yaml), a [downloaded tool](_doc/examples/14_tools_download.yaml) or a
[timeout](_doc/examples/17_step_timeout.yaml). Two larger ones:

```yaml
# with collecting outputs and re-using them in another step
state-dir: /tmp/custom-state # optional, defaults to /tmp/yafe-<runID>
runs-on: host

steps:
    - name: build # required, unique identifier
      kind: shell
      cmd: |
          echo "version=1.0.0" >> $YAFE_OUTPUT
          cp artifact.zip $YAFE_STATE/build/
      outputs:
          - name: version
            type: variable
          - name: artifact
            type: file
            path: build/artifact.zip # relative to state-dir

    - name: deploy
      kind: shell
      cmd: |
          echo "Deploying ${{ steps.build.outputs.version }}"
          unzip ${{ steps.build.outputs.artifact }}
```

```yaml
# with secrets
runs-on: host

secrets:
    - name: api_key
      from:
          env: API_KEY

    - name: db_password
      from:
          file: /run/secrets/db

steps:
    - name: build
      kind: shell
      cmd: |
          curl -H "Authorization: Bearer ${{ secrets.api_key }}" https://api.example.com

    - name: deploy
      kind: shell
      secrets:
          - name: api_key # overrides flow-level api_key for this step
            from:
                env: DEPLOY_API_KEY
          - name: deploy_token # step-specific secret
            from:
                file: /run/secrets/deploy
      cmd: |
          echo "Using deploy key: ${{ secrets.api_key }}"
          curl -H "X-Token: ${{ secrets.deploy_token }}" https://deploy.example.com
```

Ready-made flows which report updates to [upda](https://git.myservermanager.com/varakh/upda), e.g. pending OS
packages or newer container images, are in [`_doc/contrib/flows`](_doc/contrib/flows).

## Configuration

`yafe serve` reads these environment variables. All of them can also be given as command-line arguments, e.g.,
`yafe serve --queue-dir=...`.

| Variable                           | Description                                                                             | Default                |
| ---------------------------------- | --------------------------------------------------------------------------------------- | ---------------------- |
| `YAFE_SOCKET_ENABLED`              | Enable Unix socket listener                                                             | `false`                |
| `YAFE_SOCKET_FILE`                 | Unix socket path                                                                        | `<runtime>/yafe.sock`  |
| `YAFE_HTTP_ENABLED`                | Enable HTTP listener                                                                    | `true`                 |
| `YAFE_HTTP_LISTEN`                 | HTTP listen address (`:8080` in the docker image)                                       | `127.0.0.1:8080`       |
| `YAFE_HTTP_ALLOWED_HOSTS`          | Domains yafe is reachable at (comma-separated), required when using one without auth    | -                      |
| `YAFE_HTTP_MAX_BODY_SIZE`          | Maximum size of API request bodies in bytes, larger ones get `413`                      | `5242880` (5 MB)       |
| `YAFE_METRICS_ENABLED`             | Serve Prometheus metrics under `/metrics` on their own listener                         | `false`                |
| `YAFE_METRICS_LISTEN`              | Metrics listen address (`:9090` in the docker image)                                    | `127.0.0.1:9090`       |
| `YAFE_MCP_ENABLED`                 | Serve an MCP server for AI agents at `/api/v1/mcp`, see [MCP](#mcp)                     | `false`                |
| `YAFE_QUEUE_DIR`                   | Queue directory                                                                         | `<state>/queue`        |
| `YAFE_FLOWS_DIR`                   | Flows directory                                                                         | `<state>/flows`        |
| `YAFE_CLEANUP_DONE`                | Retention for completed jobs, `0` keeps them                                            | `168h` (7 days)        |
| `YAFE_CLEANUP_FAILED`              | Retention for failed jobs, `0` keeps them                                               | `720h` (30 days)       |
| `YAFE_CLEANUP_TOOLS`               | Retention for cached tool downloads no job used, `0` keeps them                         | `720h` (30 days)       |
| `YAFE_POLL_INTERVAL`               | Queue poll interval                                                                     | `1s`                   |
| `YAFE_WORKERS`                     | Number of jobs to run at the same time                                                  | `1`                    |
| `YAFE_STEP_ENV`                    | Variables steps get from yafe's environment (comma-separated), others are left out      | see above              |
| `YAFE_STEP_SANDBOX`                | Restrict the files steps can access, see [step sandbox](#step-sandbox)                  | `false`                |
| `YAFE_STEP_SANDBOX_PATHS`          | Directories sandboxed steps can read and execute (comma-separated)                      | see below              |
| `YAFE_STEP_SANDBOX_RW_PATHS`       | Directories sandboxed steps can also write (comma-separated)                            | -                      |
| `YAFE_STEP_TIMEOUT`                | Longest time a step may run, also if its own `timeout` is longer, `0` turns it off      | `0`                    |
| `YAFE_TOOL_CACHE_DIR`              | Keeps tool downloads for later runs, see [tool fields](#tool-fields)                    | `<state>/tools`        |
| `YAFE_TOOL_TIMEOUT`                | Longest time an attempt to download a tool may take, `0` turns it off                   | `0`                    |
| `YAFE_SCHEDULES_DIR`               | Schedules directory                                                                     | `<state>/schedules`    |
| `YAFE_AUTH_USER`                   | Single user name                                                                        | -                      |
| `YAFE_AUTH_KEY`                    | Single user bcrypt-hashed key                                                           | -                      |
| `YAFE_AUTH_ROLE`                   | Single user roles (comma-separated)                                                     | -                      |
| `YAFE_AUTH_FILE`                   | Path to auth file                                                                       | -                      |
| `YAFE_AUTH_SOCKET`                 | Require auth for Unix socket                                                            | `false`                |
| `YAFE_AUTH_HTTP`                   | Require auth for HTTP. Always on when any credentials are configured                    | `false`                |
| `YAFE_AUTH_KEYS_FILE`              | File storing the API keys managed at runtime                                            | `<state>/keys.json`    |
| `YAFE_SECRETS_KEY`                 | Key of the [secret store](#secret-store), base64 of 32 bytes, environment only          | -                      |
| `YAFE_SECRETS_FILE`                | File storing the secret store                                                           | `<state>/secrets.json` |
| `YAFE_AUTH_OIDC_ISSUER_URL`        | OpenID Connect issuer URL, enables single sign-on                                       | -                      |
| `YAFE_AUTH_OIDC_CLIENT_ID`         | Client ID the web interface signs in with, required with an issuer                      | -                      |
| `YAFE_AUTH_OIDC_AUDIENCE`          | Value expected in the `aud` claim of access tokens                                      | client ID              |
| `YAFE_AUTH_OIDC_SCOPES`            | Scopes the web interface requests                                                       | `openid profile email` |
| `YAFE_AUTH_OIDC_USERNAME_CLAIM`    | Claim shown as user name, falls back to `sub`                                           | `preferred_username`   |
| `YAFE_AUTH_OIDC_ROLES_CLAIM`       | Claim holding the roles, a dotted path reaches nested claims                            | `groups`               |
| `YAFE_AUTH_OIDC_ROLE_PREFIX`       | Prefix of role names in the roles claim                                                 | `yafe:`                |
| `YAFE_AUTH_OIDC_DISCOVERY_TIMEOUT` | How long to wait for the identity provider on start                                     | `10s`                  |
| `YAFE_AUTH_TRUSTED_PROXIES`        | Reverse proxy IPs or CIDR ranges (comma-separated), needed to limit logins per client   | -                      |
| `YAFE_AUTH_LIMIT_MAX_FAILURES`     | Failed logins per client IP before it gets `429`                                        | `5`                    |
| `YAFE_AUTH_LIMIT_WINDOW`           | Time after which failed logins are forgotten                                            | `1m`                   |
| `YAFE_AUTH_LIMIT_MAX_CLIENTS`      | Client IPs with failed logins to track. When full, new IPs get `429`                    | `10000`                |
| `YAFE_AUTH_LIMIT_MAX_CHECKS`       | API keys checked at the same time, each keeps one CPU core busy                         | `2`                    |
| `YAFE_AUTH_LIMIT_CHECK_WAIT`       | Time a request waits for its API key to be checked before it gets `429`                 | `5s`                   |
| `YAFE_SH_CSP_ENABLED`              | Emit `Content-Security-Policy` header for web interface responses                       | `false`                |
| `YAFE_SH_CSP_VALUE`                | CSP directive string (defaults to a strict single-origin SPA policy when not set)       | -                      |
| `YAFE_SH_HSTS_ENABLED`             | Emit `Strict-Transport-Security` header (enable only when end-user connection is HTTPS) | `false`                |
| `YAFE_SH_HSTS_MAX_AGE`             | HSTS `max-age` duration                                                                 | `8760h`                |
| `YAFE_SH_HSTS_INCLUDE_SUB_DOMAINS` | Append `; includeSubDomains` to the HSTS header value                                   | `false`                |
| `YAFE_SH_HSTS_PRELOAD`             | Append `; preload` to the HSTS header value (requires `INCLUDE_SUB_DOMAINS`)            | `false`                |

`<state>` is `$XDG_STATE_HOME/yafe` (`~/.local/state/yafe` without it), `<runtime>` is `$XDG_RUNTIME_DIR/yafe`
(`/tmp/yafe-<uid>/yafe` without it). The [container image](#container) keeps everything in `/data` instead.

## Security

### Authentication

The daemon API can be secured with API key authentication and role-based access control.

**Generating a hashed key:**

```shell
yafe auth hash
# Enter API key: ****
# $2a$10$...
```

**Auth file format** (`user:bcrypt_hash:roles`):

```
# Comments start with #
admin:$2a$10$...:jobs:read,jobs:write,flows:read,flows:write,schedules:read,schedules:write,keys:read,keys:write,secrets:read,secrets:use,secrets:write
viewer:$2a$10$...:jobs:read,flows:read,schedules:read
deployer:$2a$10$...:jobs:write,flows:read
```

Changes to the auth file apply within 5 seconds, without a restart. If the changed file is invalid, yafe logs an error
and keeps the previous users. Replace the file in one step (e.g., write a new file and `mv` it over the old one),
otherwise yafe may use a half-written file for up to 5 seconds.

**Available roles:**

| Role              | Permissions                                      |
| ----------------- | ------------------------------------------------ |
| `jobs:read`       | List jobs, get a job's details                   |
| `jobs:write`      | Enqueue, cancel and dequeue jobs                 |
| `flows:read`      | List flows, get a flow's details                 |
| `flows:write`     | Add (or overwrite) a flow and delete a flow      |
| `schedules:read`  | List schedules, get a schedule's details         |
| `schedules:write` | Create, update, delete, enable/disable schedules |
| `keys:read`       | List API keys managed at runtime                 |
| `keys:write`      | Create, update and revoke API keys               |
| `secrets:read`    | List secrets and their flows, never values       |
| `secrets:use`     | Change flows granted a secret, and so read it    |
| `secrets:write`   | Manage secrets and grants, includes secrets:use  |

**Starting the daemon with authentication:**

```shell
# Using auth file (recommended)
yafe serve --auth-file /etc/yafe/auth

# Using inline credentials (single user)
yafe serve --auth-user admin --auth-key '$2a$10$...' --auth-role 'jobs:read,jobs:write,schedules:read'

# Require auth for both HTTP and Unix socket
yafe serve --auth-file /etc/yafe/auth --socket --auth-socket
```

**Single sign-on (OpenID Connect):**

With `YAFE_AUTH_OIDC_ISSUER_URL`, the web interface signs in at an identity provider itself (authorization code flow
with PKCE) and sends the access token as `Authorization: Bearer`. yafe keeps no login state and only verifies the
token's signature, issuer, audience and expiry. The web interface then only offers single sign-on and goes to the
identity provider right away, while API keys keep working for integrations and the CLI.

```shell
yafe serve --auth-oidc-issuer-url https://id.example.com/realms/main --auth-oidc-client-id yafe
```

The issuer is discovered at `/.well-known/openid-configuration` when yafe starts. yafe doesn't start when it can't reach
the identity provider within 10 seconds (`YAFE_AUTH_OIDC_DISCOVERY_TIMEOUT`), since nobody could sign in. With Docker
Compose, let it restart (`restart: unless-stopped`) while the identity provider is still starting.

The web interface takes its settings from yafe (`/api/v1/auth/config`), so nothing has to be configured for it
separately, also not for the dev server.

With `YAFE_SH_CSP_ENABLED` and no `YAFE_SH_CSP_VALUE` of its own, the issuer's origin is added to `connect-src` and
`frame-src` of the default policy, since the web interface talks to the identity provider directly. A custom
`YAFE_SH_CSP_VALUE` has to allow that origin itself.

**Roles with single sign-on:**

The roles are the same as for API keys (see above). Each value of the roles claim which is the prefix followed by a
role name grants that role, e.g. `yafe:jobs:read` with the default prefix `yafe:`. With `YAFE_AUTH_OIDC_ROLE_PREFIX=`
(empty), the values have to be the role names themselves. Other values are ignored.

The roles claim may be a list of strings, a single string or an object whose keys are the values (Zitadel). A dotted
path such as `resource_access.yafe.roles` reaches nested claims; a claim whose name contains dots itself is found as
well.

A user without any role can sign in but reaches nothing and is told so. The web interface only shows what the roles
allow. Users with `keys:write` can create API keys for integrations, but only with roles they have themselves, and
only change or delete keys whose roles they have.

Roles are read from every access token, not only at sign-in, so the access token lifetime bounds how long a removed
role keeps working.

**Identity provider setup:** see [_doc/oidc.md](_doc/oidc.md) for the client settings, token renewal, Keycloak and
Zitadel.

**API keys managed at runtime:**

Once any credentials are configured, users with `keys:write` can create, change and revoke API keys in the web
interface or with `/api/v1/keys`, for integrations. A key can only get roles its creator has. The key is shown once,
looks like `yafe_<id>_<secret>` and is used like any other API key. Changes apply immediately. Keys are stored with
bcrypt hashes in `YAFE_AUTH_KEYS_FILE`; the auth file and `YAFE_AUTH_USER` keep working as before.

**Sending API keys:**

Clients send an API key as `X-Api-Key` header, or as `Authorization: Bearer` for clients which can't set other
headers. A bearer token shaped like a JWT (three parts separated by dots) is checked as single sign-on token instead,
so keys sent this way must not contain two dots.

**Without authentication:**

Websites you visit can't use your browser to access yafe. For this, yafe only accepts requests to IP addresses,
`localhost` and names without a dot (e.g., `http://yafe:8080`). To use a domain, add it to `YAFE_HTTP_ALLOWED_HOSTS`. A
reverse proxy must pass on the original `Host` header.

**Failed logins:**

After 5 failed logins within a minute, with API keys or single sign-on tokens, a client IP gets `429` until the minute
is over. Expired tokens don't count, so a session which ends doesn't block the next sign-in. Keys which already worked
since the daemon started or the auth file changed are not affected. Change the limits with the `YAFE_AUTH_LIMIT_*`
variables.

Behind a reverse proxy, set `YAFE_AUTH_TRUSTED_PROXIES` to the proxy's IP. Otherwise,
all clients share the proxy's IP and are blocked together.

**Client authentication:**

```shell
# Via environment variable (recommended)
export YAFE_API_KEY=mysecretkey
yafe jobs list

# Via flag
yafe jobs list --api-key mysecretkey
```

### Secret Store

yafe can store secrets itself, so they can be added and changed at runtime instead of through its environment. Start
yafe with an encryption key, which enables the secret store in the web interface and at `/api/v1/secrets`:

```shell
export YAFE_SECRETS_KEY=$(openssl rand -base64 32)
yafe serve
```

Keep the key safe: without it, the stored secrets can't be read, and there is no way to change it. To use a new key,
start with a new `YAFE_SECRETS_FILE` and add the secrets again. yafe doesn't start with a wrong key, or without one
while `YAFE_SECRETS_FILE` exists, because its grants would no longer be guarded. Every listener must require auth
(`YAFE_AUTH_SOCKET` for the socket, credentials for HTTP), otherwise steps could grant themselves secrets through the
API. The key is only accepted as environment variable, because steps can read yafe's command line. Secrets are stored
AES-GCM encrypted in `YAFE_SECRETS_FILE`.

Add a secret in the web interface or with the API, and grant it to the flows which may use it. Flows don't need to
exist yet:

```shell
curl -X POST http://localhost:8080/api/v1/secrets -H "X-Api-Key: $KEY" \
  -d '{"name": "deploy-token", "value": "s3cret", "flows": ["deploy"]}'
```

A flow uses it with `from: store`, see [the example](_doc/examples/16_secrets_store.yaml):

```yaml
runs-on: host
secrets:
    -   name: token
        from:
            store: deploy-token
steps:
    -   kind: shell
        cmd: curl -H "Authorization: Bearer ${{ secrets.token }}" https://example.com/deploy
```

A job of a flow which isn't granted the secret fails, unless the secret is `optional`. `yafe run` can't use stored
secrets. Values are never shown again after they are saved, and are masked in job logs like other secrets. Renaming a
flow keeps its grants, deleting it
removes them.

Users with `secrets:write` manage secrets and which flows they are granted to. Changing, renaming or deleting a flow
which is granted a secret requires `secrets:use` (or `secrets:write`) in the API and the web interface. This includes
names without a flow yet. `secrets:use` is for flow authors who shouldn't manage secrets, but it lets them read every
granted secret through the flows they change.

Steps run as the same user as yafe, so a flow author can still read and write files yafe can, such as the logs of
other jobs. A step can also rewrite the file of a granted flow, which gets around the check above. Only grant secrets
when every user with `flows:write` is trusted with them, or turn on the [step sandbox](#step-sandbox).

### Step Sandbox

By default, steps can access every file yafe can. With `YAFE_STEP_SANDBOX=true`, steps are restricted
with [Landlock](https://docs.kernel.org/userspace-api/landlock.html), which needs Linux 5.13 or newer and no root. yafe
doesn't start if the kernel doesn't support it. `yafe run` takes the same options as flags, e.g. `--step-sandbox`.

A sandboxed step can:

- read and execute the directories in `YAFE_STEP_SANDBOX_PATHS`, by default `/bin`, `/sbin`, `/usr`, `/lib`, `/lib32`,
  `/lib64`, `/etc`, `/opt`, `/nix/store`, `/run/systemd/resolve`, `/dev`, `/proc` and `/sys`
- write its own `state-dir`, `/dev/null`, and the directories in `YAFE_STEP_SANDBOX_RW_PATHS`
- use the network

Everything else is denied, including yafe's data (flows, jobs and their logs, API keys, secrets), the home directory,
`/tmp` and the state directories of other jobs. `TMPDIR` points to `_tmp` in the step's `state-dir`. Steps can't send
signals to, trace or read the environment of processes outside their own sandbox. Setuid programs such as `sudo` don't
gain privileges.

yafe refuses paths which overlap its data, and fails jobs whose `state-dir` does. Flows which need more, such as
`~/.ssh`, `~/.cache` or the Docker socket, need it added to the paths. A writable directory shared by all flows lets
one flow change what another one runs, for example through a package cache, so add only what is needed.

Secrets with `from: env` or `from: file` are read by yafe, so with the sandbox they only see what the steps could see
themselves: variables passed to steps, and files below the sandbox paths. Use the [secret store](#secret-store) to give
sandboxed flows other secrets.

The sandbox doesn't cover yafe's API: the [secret store](#secret-store) requires auth on every listener for that reason.

## Deployment

### Container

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

### Kubernetes

yafe publishes a Helm chart with every release. It runs one pod with a `PersistentVolumeClaim` for `/data`.

```shell
helm repo add yafe https://git.myservermanager.com/api/packages/varakh/helm
helm show values yafe/yafe > values.yaml
helm install yafe yafe/yafe -f values.yaml
```

The chart takes the [configuration](#configuration) of yafe as environment variables: plain ones in `env`, secret ones
in `secretEnv` or in an `existingSecret` whose keys are the variable names.

By default, the chart enables [API keys](#authentication) and the [secret store](#secret-store) with a user `admin`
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

Set `authFile.users` to the content of an [auth file](#authentication), or `authFile.existingSecret` to a Secret with
it in the key `auth`, and `env.YAFE_AUTH_USER` to `null`. Changes to it apply without a restart, once Kubernetes
updated the mounted Secret. For single sign-on, set the `YAFE_AUTH_OIDC_*` variables in `env`.

As a [single instance](#container), yafe runs as at most one replica, and the chart refuses more. Its `Recreate`
strategy stops the old pod before the new one starts, and the `ReadWriteOncePod` volume keeps a second pod off it. Use
`ReadWriteOnce` where the storage lacks `ReadWriteOncePod`. On `SIGTERM` yafe stops running steps and marks their jobs
as failed. The volume is kept when the chart is uninstalled, `persistence.existingClaim` uses one of your own.

[`chart/examples/oidc.yaml`](chart/examples/oidc.yaml) shows OIDC login and an ingress,
[`chart/examples/auth-file.yaml`](chart/examples/auth-file.yaml) an auth file.

### Metrics

With `YAFE_METRICS_ENABLED=true`, `yafe serve` serves [Prometheus](https://prometheus.io) metrics under `/metrics` on a
listener of its own, `YAFE_METRICS_LISTEN`. It is not protected, so it listens on `127.0.0.1:9090` by default, and on
`:9090` in the container image. Keep the port off public networks: the chart adds it to the pod and the service, but the
ingress does not route to it.

Besides the metrics of the Go runtime and the process (`go_*`, `process_*`), there are the requests to the API:

| Metric                               | Labels          | Description                          |
| ------------------------------------ | --------------- | ------------------------------------ |
| `yafe_http_requests_total`           | `route`, `code` | API requests by status code          |
| `yafe_http_request_duration_seconds` | `route`         | Duration of API requests (histogram) |

`route` is the matched route, such as `GET /api/v1/jobs/{id}`, and empty for requests no route matches. There is a
[Grafana dashboard](_doc/grafana/yafe.json) for these metrics: create a new dashboard and replace its JSON model with the
file's contents, which keeps the data source selectable.

```yaml
scrape_configs:
    - job_name: yafe
      static_configs:
          - targets: ["<address of yafe>:9090"]
```

### Tracing

`yafe serve` exports traces over OTLP/HTTP to any backend which takes OTLP, such as Jaeger, Grafana Tempo or an
OpenTelemetry Collector. Tracing is off unless `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` is
set. The other [OpenTelemetry environment variables](https://opentelemetry.io/docs/languages/sdk-configuration/) apply
as well, e.g., `OTEL_SERVICE_NAME` (default `yafe`) or `OTEL_TRACES_SAMPLER`.
`OTEL_BSP_EXPORT_TIMEOUT` (default 30000 ms) limits each export, also of the last spans when `yafe serve` stops. Lower
it if an unreachable backend must not delay the stop, e.g., beyond the termination grace period of a pod.

```yaml
env:
    - name: OTEL_EXPORTER_OTLP_ENDPOINT
      value: http://jaeger-collector.observability:4318
```

A job's trace starts at the API request or schedule which enqueued it, and has a span for the tool downloads and one for
each step. Failed jobs and steps are marked as errors, with the job's error message. Within a trace, reading and writing
flows, jobs, schedules, API keys and secrets, and checking an API key, have spans of their own. Step commands, outputs
and logs are not exported. Requests to the API continue the trace of a `traceparent` header, and answer with a
`traceresponse` header naming their trace. Their spans have the attributes of the
[HTTP semantic conventions](https://opentelemetry.io/docs/specs/semconv/http/http-spans/), such as the route, the
client's address and the user agent, but no headers. The profile and the auth configuration, which the web interface
asks for on every page load, are not traced.

A job's trace is found by the `job.id` attribute of its `job` span, e.g., in Jaeger with the operation `job` and the tag
`job.id=<id>`, or in Tempo with `{ name = "job" && span.job.id = "<id>" }`. Its trace ID is in the `trace_id` field of
the daemon's log lines for the job. The web interface's messages for server errors name their trace.

## Development and contribution

The most straightforward way to get started is by looking into available commands inside the `Makefile`.

For the full setup, you need the following tools:

- go (see minimum version in `go.mod`)
- make to execute commands of the `Makefile`
- Node and pnpm for the front-end

Quick start is to open two terminals and run each of the commands in one of them:

```shell
make dev-server
make dev-web
```

### Git workflow

The main branch is `main`. It's protected and only eligible users can push to it. Merge requests to protected branches
are safeguarded: they need review or at least a successful pipeline run to be merged.

- Use conventional commits as commit style and branch naming strategy, e.g., `feat/`, `fix/`, `refactor/`, `chore/`, or
  `ci/`
- **All** merge request commits should have a meaningful commit **title** and **message** stating the **why**
- Use atomic git commits, separate **preparatory** from **functional** commits to speed up review
- Avoid merging trunk back, use `git-rebase`

### Pipeline workflow

Pipeline runs

- on merge request change (open, new push, ...)
- on protected branches

This means you need to create a merge request to trigger a pipeline run. Without merge request, no build is triggered,
thus your code cannot be merged.

### Dependency updates

Dependency updates are handled by Renovate using the `renovate.json5` file. The base branch is `main`.

Major updates undergo manual review.

### Releases

The version in the files `.versync.yaml` lists is always the version of the next release. On every push, the
[version guard](https://git.myservermanager.com/msm/forgejo-actions-version-guard) requires it to be the next patch
after the last tag, unless the commits since then call for more: a `feat` needs the next minor version, a breaking
change the next major version, or the next minor version while the major version is 0. An MR that adds the first `feat`
or breaking change since the last release raises the version itself with `versync bump minor` or `versync bump major`
in `nix develop`.

The `release.yaml` workflow releases `main` through
[auto-release](https://git.myservermanager.com/msm/forgejo-actions-auto-release):

- on the 1st of every month at 04:00 UTC, if the pipeline passed on the latest commit of `main`, never a major version
- when run by hand on `main`, majors included. It does not check the pipeline, so start it only on a green `main`

It releases only if there are commits since the last tag that would appear in the changelog. It tags the current commit
with the version from the files, raises them to the next patch in a `release: prepare next cycle` commit and pushes
both. The same run then publishes the tag: the binaries, the OCI image, the chart and a Forgejo release with the
changelog from `git-cliff`. Pushing a tag publishes nothing. The tag in the Nix install example is updated by hand.
