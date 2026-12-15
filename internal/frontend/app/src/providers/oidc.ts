import type { components } from '../types/api';
import { User, UserManager } from 'oidc-client-ts';

type AuthConfig = components['schemas']['AuthConfigResponse'];

export const LOGIN_PATH = '/login';
export const LOGIN_CALLBACK_PATH = '/login/callback';
export const SESSION_EXPIRED_PATH = '/session-expired';

let authConfig: AuthConfig = { api_keys: false, secrets: false };
let userManager: UserManager | null = null;

// Signing in depends on it, so it is loaded once before the app renders
export async function loadAuthConfig(): Promise<void> {
	try {
		const response = await fetch('/api/v1/auth/config');
		if (response.ok) {
			authConfig = await response.json();
		}
	} catch {
		// without it, only API keys are offered
	}

	const oidc = authConfig.oidc;
	if (oidc) {
		userManager = new UserManager({
			authority: oidc.issuer_url,
			client_id: oidc.client_id,
			scope: oidc.scopes,
			redirect_uri: `${window.location.origin}${LOGIN_CALLBACK_PATH}`,
			post_logout_redirect_uri: `${window.location.origin}${LOGIN_PATH}`,
			// renews with the refresh token where the identity provider issued one, in a hidden frame otherwise
			automaticSilentRenew: true,
			// a refresh token outlives the access token, so signing out must not leave it usable
			revokeTokensOnSignout: true
		});
	}
}

export function getAuthConfig(): AuthConfig {
	return authConfig;
}

export function getUserManager(): UserManager | null {
	return userManager;
}

// The library keeps the user in session storage under this key, which lets requests read the token synchronously
export function getOidcAccessToken(): string | undefined {
	const oidc = authConfig.oidc;
	if (!oidc) {
		return undefined;
	}

	const stored = sessionStorage.getItem(`oidc.user:${oidc.issuer_url}:${oidc.client_id}`);
	if (!stored) {
		return undefined;
	}

	const user = User.fromStorageString(stored);
	return user.expired ? undefined : user.access_token;
}

// Where to return after signing in, as Refine's login and CatchAllNavigate use it. A request can still fail after the
// app went to a sign-in page, which then keeps where that page returns to instead of returning to itself.
export function withReturnTo(path: string, returnTo: string | null | undefined): string {
	const [returnPath, query] = (returnTo ?? '').split('?');
	if ([LOGIN_PATH, LOGIN_CALLBACK_PATH, SESSION_EXPIRED_PATH].includes(returnPath)) {
		returnTo = new URLSearchParams(query).get('to');
	}
	return returnTo && returnTo !== '/' ? `${path}?to=${encodeURIComponent(returnTo)}` : path;
}

export function currentPath(): string {
	return `${window.location.pathname}${window.location.search}`;
}
