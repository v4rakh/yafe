# Usage

## Direct Execution

Create your flow `myflow.yaml`

```yaml
runs-on: host
steps:
    - cmd: echo "Flow execution works!"
      kind: shell
```

Then, run it with `yafe run myflow.yaml`. Steps run like jobs of the daemon: without input from the terminal, with
secrets masked in their output.

## Daemon Mode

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

## Job Inputs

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

## Secret Store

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

A flow uses it with `from: store`, see [the example](./examples/16_secrets_store.yaml):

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
when every user with `flows:write` is trusted with them, or turn on the [step sandbox](./Configuration.md#step-sandbox).

## REST API

See [OpenAPI specification](./api.yaml) for the full API specification.

## MCP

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
