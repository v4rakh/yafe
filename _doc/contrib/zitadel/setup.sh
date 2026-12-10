#!/bin/sh
# Creates an organization with the yafe project, its roles, the web interface's application and three users in a
# fresh local Zitadel, then prints the options yafe needs. Run through compose, see README.md. Not idempotent:
# start from a fresh instance (podman compose down -v) to run it again.
set -eu

ZITADEL="${ZITADEL:-http://localhost:8280}"
PASSWORD="${PASSWORD:-Password1!}"

wait_for() {
	i=0
	until eval "$1"; do
		i=$((i + 1))
		[ "$i" -lt 90 ] || { echo "Gave up waiting: $2" >&2; exit 1; }
		sleep 2
	done
}

wait_for "[ -s /machinekey/pat.txt ]" "Zitadel did not write its setup token, see its log"
PAT="$(cat /machinekey/pat.txt)"
ORG=""

api() {
	# curl drops the organization header while ORG is empty, the call then applies to the setup user's organization
	curl -sS --fail-with-body -X "$1" "$ZITADEL$2" -H "Authorization: Bearer $PAT" -H "Content-Type: application/json" \
		-H "x-zitadel-orgid: $ORG" -d "$3"
}

# ready answers before the API does, an authenticated call tells when the setup user can be used
wait_for "curl -sf $ZITADEL/auth/v1/users/me -H 'Authorization: Bearer $PAT' >/dev/null" "Zitadel is not ready at $ZITADEL"

# new instances send users to Login V2, a separate application; the built-in login is enough for trying yafe
api PUT /v2/features/instance '{"loginV2":{"required":false}}' >/dev/null

# yafe sees a changed role with the next access token, 12 hours by default
api PUT /admin/v1/settings/oidc '{"accessTokenLifetime":"300s","idTokenLifetime":"300s",
	"refreshTokenIdleExpiration":"1296000s","refreshTokenExpiration":"2592000s"}' >/dev/null

# yafe's users and project live in an organization of their own, apart from the instance's administration
ORG="$(api POST /v2/organizations '{"name":"yafe"}' | jq -r .organizationId)"

# role assertion puts the roles into the tokens, the check is left off so yafe's own no-role page can be tried
PROJECT="$(api POST /management/v1/projects '{"name":"yafe","projectRoleAssertion":true,"projectRoleCheck":false}' | jq -r .id)"

# role keys are yafe's role names, so yafe runs with an empty role prefix
ROLES="jobs:read jobs:write flows:read flows:write schedules:read schedules:write keys:read keys:write"
api POST "/management/v1/projects/$PROJECT/roles/_bulk" "$(printf '%s\n' $ROLES |
	jq -R '{key:.,displayName:.}' | jq -s '{roles:.}')" >/dev/null

# a public client with PKCE, JWT access tokens since yafe verifies them itself, dev mode to allow plain http
CLIENT="$(api POST "/management/v1/projects/$PROJECT/apps/oidc" '{
	"name":"yafe",
	"redirectUris":["http://localhost:8080/login/callback","http://localhost:5173/login/callback"],
	"postLogoutRedirectUris":["http://localhost:8080/login","http://localhost:5173/login"],
	"responseTypes":["OIDC_RESPONSE_TYPE_CODE"],
	"grantTypes":["OIDC_GRANT_TYPE_AUTHORIZATION_CODE","OIDC_GRANT_TYPE_REFRESH_TOKEN"],
	"appType":"OIDC_APP_TYPE_USER_AGENT",
	"authMethodType":"OIDC_AUTH_METHOD_TYPE_NONE",
	"accessTokenType":"OIDC_TOKEN_TYPE_JWT",
	"accessTokenRoleAssertion":true,
	"devMode":true}' | jq -r .clientId)"

# access tokens carry no user name, an action on the complement token flow (2) adds it before one is issued (5)
ACTION="$(api POST /management/v1/actions "$(jq -n --arg script 'function yafe_username(ctx, api) {
	api.v1.claims.setClaim("preferred_username", ctx.v1.getUser().username);
}' '{name:"yafe_username",script:$script,timeout:"10s",allowedToFail:true}')" | jq -r .id)"
api POST /management/v1/flows/2/trigger/5 "{\"actionIds\":[\"$ACTION\"]}" >/dev/null

# user <name> [roles...]
user() {
	name="$1"
	shift
	id="$(api POST /v2/users/human "{
		\"username\":\"$name\",
		\"profile\":{\"givenName\":\"$name\",\"familyName\":\"yafe\"},
		\"email\":{\"email\":\"$name@example.com\",\"isVerified\":true},
		\"password\":{\"password\":\"$PASSWORD\",\"changeRequired\":false}}" | jq -r .userId)"
	if [ "$#" -gt 0 ]; then
		api POST "/management/v1/users/$id/grants" "$(printf '%s\n' "$@" |
			jq -R . | jq -s --arg p "$PROJECT" '{projectId:$p,roleKeys:.}')" >/dev/null
	fi
}

user alice $ROLES
user bob jobs:read flows:read schedules:read
user carol

cat <<EOF

Users alice (all roles), bob (read only) and carol (no role), each with password $PASSWORD.

Console: $ZITADEL/ui/console
Instance admin: zitadel-admin@zitadel.localhost with password Password1!, which has to be changed on first login.

yafe serve \\
  --auth-oidc-issuer-url $ZITADEL \\
  --auth-oidc-client-id $CLIENT \\
  --auth-oidc-scopes 'openid profile offline_access urn:zitadel:iam:org:projects:roles' \\
  --auth-oidc-roles-claim urn:zitadel:iam:org:project:roles \\
  --auth-oidc-role-prefix ''

or with environment variables:

YAFE_AUTH_OIDC_ISSUER_URL=$ZITADEL
YAFE_AUTH_OIDC_CLIENT_ID=$CLIENT
YAFE_AUTH_OIDC_SCOPES='openid profile offline_access urn:zitadel:iam:org:projects:roles'
YAFE_AUTH_OIDC_ROLES_CLAIM=urn:zitadel:iam:org:project:roles
YAFE_AUTH_OIDC_ROLE_PREFIX=
EOF
