# README

A local Keycloak to try single sign-on with _yafe_. It runs in development mode with an in-memory database, so nothing
survives a restart and it must not be exposed.

`yafe-realm.json` is imported on start and contains

- the realm `yafe`,
- the public client `yafe` with PKCE (`S256`), redirect URIs for `http://localhost:8080` and the web interface's dev
  server on `http://localhost:5173`, and an audience mapper, since Keycloak's access tokens are meant for `account`
  otherwise,
- yafe's roles as client roles,
- the users `alice` (all roles), `bob` (read only) and `carol` (no role), each with their user name as password.

## Run

```shell
podman compose up    # or docker compose up
```

Keycloak listens on `http://localhost:8180`, its admin console accepts `admin`/`admin`.

Start _yafe_ with single sign-on:

```shell
yafe serve \
  --auth-oidc-issuer-url http://localhost:8180/realms/yafe \
  --auth-oidc-client-id yafe \
  --auth-oidc-roles-claim resource_access.yafe.roles \
  --auth-oidc-role-prefix ''
```

or with environment variables:

```shell
YAFE_AUTH_OIDC_ISSUER_URL=http://localhost:8180/realms/yafe
YAFE_AUTH_OIDC_CLIENT_ID=yafe
YAFE_AUTH_OIDC_ROLES_CLAIM=resource_access.yafe.roles
YAFE_AUTH_OIDC_ROLE_PREFIX=
```

The web interface needs no variables of its own, also not with `make dev-web`: it gets these settings from _yafe_.

Open `http://localhost:8080`, or `http://localhost:5173` with `make dev-web`.

## What to try

- `alice` sees everything, including API keys, and can only give keys roles she has.
- `bob` sees flows, jobs and schedules, but no buttons to change them.
- `carol` signs in and is told that no role is assigned.
- Take a role away in the admin console (_Users_, _Role mapping_). _yafe_ applies it with the next access token, which
  Keycloak issues every 5 minutes by default.
- Signing out ends the Keycloak session as well.
- Stop Keycloak: the login page reports the identity provider as unreachable instead of redirecting, while API keys
  created by `alice` keep working for the API.
