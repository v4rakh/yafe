# Identity provider setup

How to set up an identity provider for yafe's [single sign-on](../README.md#authentication).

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
