# README

A local Zitadel to try single sign-on with _yafe_. It uses a fixed master key and no TLS, so it must not be exposed.

On first start Zitadel creates a machine user `setup` and writes its token into a volume. `setup.sh` uses that token
to create the organization `yafe`, so _yafe_'s users stay apart from the instance's administration in the default
organization `ZITADEL`, and in it

- the project `yafe` with _yafe_'s roles as role keys and role assertion turned on,
- a _User Agent_ application with PKCE, the refresh token grant, JWT access tokens and development mode, which allows
  the `http` redirect URIs for `http://localhost:8080` and the web interface's dev server on `http://localhost:5173`,
- an action that adds `preferred_username` to access tokens, which otherwise carry no user name,
- the users `alice` (all roles), `bob` (read only) and `carol` (no role), each with the password `Password1!`.

It also turns off the instance's requirement for Login V2, a separate application, so the built-in login is used,
and shortens the access token lifetime from 12 hours to 5 minutes, so a role change shows quickly.

## Run

```shell
podman compose up -d                         # or docker compose
podman compose --profile setup run --rm setup
```

The setup container uses the host network to reach Zitadel as `localhost:8280`, which Zitadel requires because it
resolves its instance from the host name. That works with Docker and Podman on Linux, not with Docker Desktop.

The script prints the options for `yafe serve` and the same as environment variables, including the generated client
ID. The web interface needs no variables of its own, also not with `make dev-web`: it gets these settings from _yafe_.
Open `http://localhost:8080`, or `http://localhost:5173` with `make dev-web`.

The script is not idempotent. To start over, remove everything with `podman compose down -v`.

The console is at `http://localhost:8280/ui/console`. The instance's admin is `zitadel-admin@zitadel.localhost` with
the password `Password1!`, which has to be changed on first login. The console opens the admin's own organization;
switch to `yafe` in the organization menu at the top to see the project, the action and the users.

## What to try

- `alice` sees everything, including API keys, and can only give keys roles she has.
- `bob` sees flows, jobs and schedules, but no buttons to change them.
- `carol` signs in and is told that no role is assigned.
- Remove a user's authorization in the console (project _yafe_, _Authorizations_). _yafe_ applies it with the next
  access token, at most 5 minutes later.
- Signing out ends the Zitadel session as well.

Zitadel asks to set up a second factor after the first login, which can be skipped.
