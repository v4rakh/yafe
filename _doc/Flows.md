# Flows

This outlines the full specification of a flow and which keywords you can use in your YAML file. Flows with other
keywords are rejected, so a typo doesn't silently turn off what it was meant to configure.

See [examples](#examples) for complete flows.

## Top-Level Fields

| Field       | Type                       | Required | Default             | Description                                                                            |
| ----------- | -------------------------- | -------- | ------------------- | -------------------------------------------------------------------------------------- |
| `runs-on`   | `string`                   | ✅ Yes   | -                   | Execution environment. Valid: `host`                                                   |
| `steps`     | `array[Step]`              | ✅ Yes   | -                   | Ordered list of executable steps                                                       |
| `state-dir` | `string`                   | No       | `/tmp/yafe-<runID>` | Directory for state and output files. Deleted after the run, unless it already existed |
| `secrets`   | `array[SecretDeclaration]` | No       | `[]`                | Flow-level secrets available to all steps                                              |
| `tools`     | `array[Tool]`              | No       | `[]`                | Tools the steps need, checked or downloaded before the first step                      |

## Tool Fields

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

## Step Fields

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
example](./examples/17_step_timeout.yaml).

**Background processes:** A step does not wait for processes it leaves running in the background (`my-command &`), so
later steps can use them. Use `wait` if they must finish first, see [the
example](./examples/15_background_process.yaml).

When a flow ends, yafe stops all processes its steps left running, and kills them after 5 seconds. To keep one running,
detach it and redirect its output (`setsid my-command > /tmp/my.log 2>&1 &`).

## StepOutput Fields

| Field  | Type     | Required | Default | Description                                                  |
| ------ | -------- | -------- | ------- | ------------------------------------------------------------ |
| `name` | `string` | ✅ Yes   | -       | Output identifier for template reference                     |
| `type` | `string` | ✅ Yes   | -       | Output type. Valid: `variable`, `file`                       |
| `path` | `string` | No*      | -       | File path relative to `state-dir`. *Required if `type: file` |

## SecretDeclaration Fields

| Field      | Type           | Required | Default | Description                                  |
| ---------- | -------------- | -------- | ------- | -------------------------------------------- |
| `name`     | `string`       | ✅ Yes   | -       | Secret identifier for template               |
| `from`     | `SecretSource` | ✅ Yes   | -       | Source configuration                         |
| `optional` | `boolean`      | No       | `false` | A missing secret is empty instead of failing |

A secret is missing if its variable isn't set, its file doesn't exist, or it isn't granted to the flow or there is no
[secret store](./Usage.md#secret-store). A secret which exists but can't be read, e.g. a file the sandbox denies, still fails the
flow. See [the example](./examples/18_secrets_optional.yaml).

## SecretSource Fields

| Field   | Type     | Required | Default | Description                                                         |
| ------- | -------- | -------- | ------- | ------------------------------------------------------------------- |
| `env`   | `string` | No*      | -       | Environment variable name. Takes precedence over file               |
| `file`  | `string` | No*      | -       | File path (whitespace trimmed). Fallback if env unset               |
| `store` | `string` | No*      | -       | Name in the [secret store](./Usage.md#secret-store), not combined with others |

*At least one of `env`, `file` or `store` must be specified.

## Template Syntax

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

## Environment Variables

| Variable           | Description                                                                |
| ------------------ | -------------------------------------------------------------------------- |
| `YAFE_OUTPUT`      | File path for writing `key=value` outputs (used with `type: variable`)     |
| `YAFE_STATE`       | State directory path for storing files (used with `type: file`)            |
| `YAFE_INPUT_<KEY>` | Job inputs passed via CLI (`-i key=value`) or REST API. Key is uppercased. |

Steps get only these variables from yafe's environment: `PATH`, `HOME`, `USER`, `LANG`, `LC_ALL`, `TZ`, `TMPDIR` and
`SSL_CERT_FILE`. Others, including yafe's own configuration, are left out. `YAFE_STEP_ENV` (or `--step-env` for `serve`
and `run`) replaces this list, for example `YAFE_STEP_ENV=PATH,HOME,HTTPS_PROXY`. A step's own `env` and the variables
above are always set. To give a step a secret from yafe's environment, declare it as a secret with `from: env`.

## Examples

Each keyword has a complete example in [`_doc/examples`](./examples), such as a
[custom shell](./examples/02_shell_options.yaml), [environment variables](./examples/03_environment.yaml),
[multi-line commands](./examples/04_multiline.yaml), a [downloaded tool](./examples/14_tools_download.yaml) or a
[timeout](./examples/17_step_timeout.yaml). Two larger ones:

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
packages or newer container images, are in [`_doc/contrib/flows`](./contrib/flows).
