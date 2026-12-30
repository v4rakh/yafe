# Configuration

`yafe serve` reads these environment variables. All of them can also be given as command-line arguments, e.g.,
`yafe serve --queue-dir=...`.

| Variable                           | Description                                                                              | Default                                       |
| ---------------------------------- | ---------------------------------------------------------------------------------------- | --------------------------------------------- |
| `YAFE_SOCKET_ENABLED`              | Enable Unix socket listener                                                              | `false`                                       |
| `YAFE_SOCKET_FILE`                 | Unix socket path                                                                         | `<runtime>/yafe.sock`                         |
| `YAFE_HTTP_ENABLED`                | Enable HTTP listener                                                                     | `true`                                        |
| `YAFE_HTTP_LISTEN`                 | HTTP listen address (`:8080` in the docker image)                                        | `127.0.0.1:8080`                              |
| `YAFE_HTTP_ALLOWED_HOSTS`          | Domains yafe is reachable at (comma-separated), required when using one without auth     | -                                             |
| `YAFE_HTTP_MAX_BODY_SIZE`          | Maximum size of API request bodies in bytes, larger ones get `413`                       | `5242880` (5 MB)                              |
| `YAFE_METRICS_ENABLED`             | Serve Prometheus metrics under `/metrics` on their own listener                          | `false`                                       |
| `YAFE_METRICS_LISTEN`              | Metrics listen address (`:9090` in the docker image)                                     | `127.0.0.1:9090`                              |
| `YAFE_MCP_ENABLED`                 | Serve an MCP server for AI agents at `/api/v1/mcp`, see [MCP](./Usage.md#mcp)            | `false`                                       |
| `YAFE_QUEUE_DIR`                   | Queue directory                                                                          | `<state>/queue`                               |
| `YAFE_FLOWS_DIR`                   | Flows directory                                                                          | `<state>/flows`                               |
| `YAFE_CLEANUP_DONE`                | Retention for completed jobs, `0` keeps them                                             | `168h` (7 days)                               |
| `YAFE_CLEANUP_FAILED`              | Retention for failed jobs, `0` keeps them                                                | `720h` (30 days)                              |
| `YAFE_CLEANUP_TOOLS`               | Retention for cached tool downloads no job used, `0` keeps them                          | `720h` (30 days)                              |
| `YAFE_POLL_INTERVAL`               | Queue poll interval                                                                      | `1s`                                          |
| `YAFE_WORKERS`                     | Number of jobs to run at the same time                                                   | `1`                                           |
| `YAFE_STEP_ENV`                    | Variables steps get from yafe's environment (comma-separated), others are left out       | [see Flows](./Flows.md#environment-variables) |
| `YAFE_STEP_SANDBOX`                | Restrict the files steps can access, see [step sandbox](#step-sandbox)                   | `false`                                       |
| `YAFE_STEP_SANDBOX_PATHS`          | Directories sandboxed steps can read and execute (comma-separated)                       | see below                                     |
| `YAFE_STEP_SANDBOX_RW_PATHS`       | Directories sandboxed steps can also write (comma-separated)                             | -                                             |
| `YAFE_STEP_TIMEOUT`                | Longest time a step may run, also if its own `timeout` is longer, `0` turns it off       | `0`                                           |
| `YAFE_TOOL_CACHE_DIR`              | Keeps tool downloads for later runs, see [tool fields](./Flows.md#tool-fields)           | `<state>/tools`                               |
| `YAFE_TOOL_TIMEOUT`                | Longest time an attempt to download a tool may take, `0` turns it off                    | `0`                                           |
| `YAFE_SCHEDULES_DIR`               | Schedules directory                                                                      | `<state>/schedules`                           |
| `YAFE_AUTH_USER`                   | Single user name                                                                         | -                                             |
| `YAFE_AUTH_KEY`                    | Single user bcrypt-hashed key                                                            | -                                             |
| `YAFE_AUTH_ROLE`                   | Single user roles (comma-separated)                                                      | -                                             |
| `YAFE_AUTH_FILE`                   | Path to auth file                                                                        | -                                             |
| `YAFE_AUTH_SOCKET`                 | Require auth for Unix socket                                                             | `false`                                       |
| `YAFE_AUTH_HTTP`                   | Require auth for HTTP. Always on when any credentials are configured                     | `false`                                       |
| `YAFE_AUTH_KEYS_FILE`              | File storing the API keys managed at runtime                                             | `<state>/keys.json`                           |
| `YAFE_SECRETS_KEY`                 | Key of the [secret store](./Usage.md#secret-store), base64 of 32 bytes, environment only | -                                             |
| `YAFE_SECRETS_FILE`                | File storing the secret store                                                            | `<state>/secrets.json`                        |
| `YAFE_AUTH_OIDC_ISSUER_URL`        | OpenID Connect issuer URL, enables single sign-on                                        | -                                             |
| `YAFE_AUTH_OIDC_CLIENT_ID`         | Client ID the web interface signs in with, required with an issuer                       | -                                             |
| `YAFE_AUTH_OIDC_AUDIENCE`          | Value expected in the `aud` claim of access tokens                                       | client ID                                     |
| `YAFE_AUTH_OIDC_SCOPES`            | Scopes the web interface requests                                                        | `openid profile email`                        |
| `YAFE_AUTH_OIDC_USERNAME_CLAIM`    | Claim shown as user name, falls back to `sub`                                            | `preferred_username`                          |
| `YAFE_AUTH_OIDC_ROLES_CLAIM`       | Claim holding the roles, a dotted path reaches nested claims                             | `groups`                                      |
| `YAFE_AUTH_OIDC_ROLE_PREFIX`       | Prefix of role names in the roles claim                                                  | `yafe:`                                       |
| `YAFE_AUTH_OIDC_DISCOVERY_TIMEOUT` | How long to wait for the identity provider on start                                      | `10s`                                         |
| `YAFE_AUTH_TRUSTED_PROXIES`        | Reverse proxy IPs or CIDR ranges (comma-separated), needed to limit logins per client    | -                                             |
| `YAFE_AUTH_LIMIT_MAX_FAILURES`     | Failed logins per client IP before it gets `429`                                         | `5`                                           |
| `YAFE_AUTH_LIMIT_WINDOW`           | Time after which failed logins are forgotten                                             | `1m`                                          |
| `YAFE_AUTH_LIMIT_MAX_CLIENTS`      | Client IPs with failed logins to track. When full, new IPs get `429`                     | `10000`                                       |
| `YAFE_AUTH_LIMIT_MAX_CHECKS`       | API keys checked at the same time, each keeps one CPU core busy                          | `2`                                           |
| `YAFE_AUTH_LIMIT_CHECK_WAIT`       | Time a request waits for its API key to be checked before it gets `429`                  | `5s`                                          |
| `YAFE_SH_CSP_ENABLED`              | Emit `Content-Security-Policy` header for web interface responses                        | `false`                                       |
| `YAFE_SH_CSP_VALUE`                | CSP directive string (defaults to a strict single-origin SPA policy when not set)        | -                                             |
| `YAFE_SH_HSTS_ENABLED`             | Emit `Strict-Transport-Security` header (enable only when end-user connection is HTTPS)  | `false`                                       |
| `YAFE_SH_HSTS_MAX_AGE`             | HSTS `max-age` duration                                                                  | `8760h`                                       |
| `YAFE_SH_HSTS_INCLUDE_SUB_DOMAINS` | Append `; includeSubDomains` to the HSTS header value                                    | `false`                                       |
| `YAFE_SH_HSTS_PRELOAD`             | Append `; preload` to the HSTS header value (requires `INCLUDE_SUB_DOMAINS`)             | `false`                                       |

`<state>` is `$XDG_STATE_HOME/yafe` (`~/.local/state/yafe` without it), `<runtime>` is `$XDG_RUNTIME_DIR/yafe`
(`/tmp/yafe-<uid>/yafe` without it). The [container image](./Deployment.md#container) keeps everything in `/data` instead.

## Authentication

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

**Identity provider setup:** see [below](#identity-provider-setup) for the client settings, token renewal, Keycloak and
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

### Identity provider setup

Create a public client (no client secret) using the authorization code flow with PKCE (`S256`). For yafe at
`https://yafe.example.com`, add

- `https://yafe.example.com/login/callback` as redirect URI,
- `https://yafe.example.com/login` as post logout redirect URI,
- `https://yafe.example.com` as web origin (CORS).

For the web interface's dev server, add the same for `http://localhost:5173`. Access tokens have to be JWTs, contain
the client ID (or `YAFE_AUTH_OIDC_AUDIENCE`) in their audience and carry the roles claim.

The web interface renews the access token with the refresh token the identity provider issues alongside it, and
revokes both on sign out, which also ends the session at the identity provider. Without a refresh token it falls back
to a hidden frame at the identity provider, which browsers often block when the identity provider is on another site;
the session then ends once the access token expires and the user is asked to sign in again. Both tokens are kept in
the browser's session storage, so they last as long as the tab.

Don't request `offline_access` where the identity provider issues refresh tokens without it, as Keycloak does: an
offline token outlives the session at the identity provider, including signing out there.

- **Keycloak**: create a public client with _Standard flow_, add the client roles `jobs:read`, `jobs:write`, … and an
  _Audience_ mapper adding the client ID to the access token, since its audience is `account` otherwise. Set
  `YAFE_AUTH_OIDC_ROLES_CLAIM=resource_access.<client id>.roles` and `YAFE_AUTH_OIDC_ROLE_PREFIX=` (empty).
- **Zitadel**: create a project with the roles `jobs:read`, `jobs:write`, … and enable _Assert Roles on
  Authentication_; to keep users without a role out entirely, also _Check authorization on Authentication_. Add a
  _User Agent_ application with PKCE and the _Refresh Token_ grant, and set its token type to _JWT_, since yafe can't
  verify the default opaque token. Set `YAFE_AUTH_OIDC_ROLES_CLAIM=urn:zitadel:iam:org:project:roles`,
  `YAFE_AUTH_OIDC_ROLE_PREFIX=` (empty) and
  `YAFE_AUTH_OIDC_SCOPES=openid profile offline_access urn:zitadel:iam:org:projects:roles`; Zitadel only issues a
  refresh token for `offline_access`, and the client ID is part of the audience already.
  Zitadel's access token lives 12 hours by default and carries no user name, so `sub` is shown unless an _Action_ on
  the _Complement Token_ flow's _Pre access token creation_ trigger adds it:
  `api.v1.claims.setClaim("preferred_username", ctx.v1.getUser().username)`.

Other identity providers, such as Authentik or Authelia, should work as well, as long as they issue JWT access tokens
with the client ID in their audience and the roles in a claim.

Ready-made setups for trying this locally are in [`contrib/keycloak`](contrib/keycloak) and
[`contrib/zitadel`](contrib/zitadel).

## Step Sandbox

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
themselves: variables passed to steps, and files below the sandbox paths. Use the [secret store](./Usage.md#secret-store) to give
sandboxed flows other secrets.

The sandbox doesn't cover yafe's API: the [secret store](./Usage.md#secret-store) requires auth on every listener for that reason.
