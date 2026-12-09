import type { AuthProvider, HttpError } from '@refinedev/core';
import type { components } from '../types/api';
import i18n from '../i18n';
import { clearPermissionsCache } from './accessControlProvider';
import {
	currentPath,
	getAuthConfig,
	getOidcAccessToken,
	getUserManager,
	LOGIN_PATH,
	SESSION_EXPIRED_PATH,
	withReturnTo
} from './oidc';

type ProfileResponse = components['schemas']['ProfileResponse'];

const API_KEY_STORAGE_KEY = 'yafe_api_key';
// 'active' once signed in, 'expired' when the session ended without signing out
const SESSION_STORAGE_KEY = 'yafe_session';
const API_URL = '/api/v1';
const CACHE_DURATION = 300000; // 5 minutes

// Why the last check failed, shown on the login page it redirects to
let checkError: string | null = null;

export function getCheckError(): string | null {
	return checkError;
}

export function setCheckError(error: string | null): void {
	checkError = error;
}

// Profile cache
let profileCache: {
	data: ProfileResponse | null;
	timestamp: number;
	credential: string;
} | null = null;

export function getApiKey(): string | null {
	return sessionStorage.getItem(API_KEY_STORAGE_KEY);
}

// Headers which authenticate a request, with the API key signed in with or the access token of single sign-on
export function authHeaders(): Record<string, string> {
	const apiKey = getApiKey();
	if (apiKey) {
		return { 'X-Api-Key': apiKey };
	}
	const token = getOidcAccessToken();
	return token ? { Authorization: `Bearer ${token}` } : {};
}

// Identifies the credentials in use, a renewed token gets the profile and its roles anew
export function credentialKey(): string {
	return getApiKey() ?? getOidcAccessToken() ?? '';
}

// With single sign-on there is no other way in, so without a token yafe could only answer 401
export function isSignedOut(): boolean {
	return !credentialKey() && !!getAuthConfig().oidc;
}

export function isSessionExpired(): boolean {
	return sessionStorage.getItem(SESSION_STORAGE_KEY) === 'expired';
}

// Set by a 401, until signing in again
let unauthorized = false;

export function isUnauthorized(): boolean {
	return unauthorized;
}

export function markUnauthorized(): void {
	unauthorized = true;
}

export function startSession(): void {
	unauthorized = false;
	sessionStorage.setItem(SESSION_STORAGE_KEY, 'active');
}

// Forgets the credentials without signing out at the identity provider, and remembers that a session ended
export async function expireSession(): Promise<void> {
	if (sessionStorage.getItem(SESSION_STORAGE_KEY) === 'active') {
		sessionStorage.setItem(SESSION_STORAGE_KEY, 'expired');
	}
	sessionStorage.removeItem(API_KEY_STORAGE_KEY);
	clearProfileCache();
	clearPermissionsCache();
	await getUserManager()?.removeUser();
}

// Leaves the page for the session expired page, or for the login page when no session was active
export async function endSession(): Promise<void> {
	await expireSession();
	window.location.replace(withReturnTo(isSessionExpired() ? SESSION_EXPIRED_PATH : LOGIN_PATH, currentPath()));
}

export function clearProfileCache(): void {
	profileCache = null;
}

export async function fetchProfile(apiKey?: string): Promise<ProfileResponse | null> {
	const credential = apiKey ?? credentialKey();

	if (!apiKey && isSignedOut()) {
		return null;
	}

	// Check if cache is valid
	if (
		profileCache &&
		profileCache.credential === credential &&
		Date.now() - profileCache.timestamp < CACHE_DURATION
	) {
		return profileCache.data;
	}

	const headers: HeadersInit = {
		'Content-Type': 'application/json',
		...(apiKey ? { 'X-Api-Key': apiKey } : authHeaders())
	};

	const response = await fetch(`${API_URL}/profile`, { headers });

	if (response.status === 401) {
		profileCache = {
			data: null,
			timestamp: Date.now(),
			credential
		};
		return null;
	}

	if (response.status === 429) {
		throw new Error(i18n.t('auth.tooManyLogins'));
	}

	if (!response.ok) {
		throw new Error('Failed to fetch profile');
	}

	const data = await response.json();

	// Cache the result
	profileCache = {
		data,
		timestamp: Date.now(),
		credential
	};

	return data;
}

export const authProvider: AuthProvider = {
	login: async ({ apiKey }: { apiKey: string }) => {
		clearProfileCache();
		const profile = await fetchProfile(apiKey);

		if (!profile) {
			return {
				success: false,
				error: {
					name: 'LoginError',
					message: i18n.t('auth.invalidApiKey')
				}
			};
		}

		// Empty username means auth is not required - this shouldn't happen during login
		if (!profile.username) {
			return {
				success: false,
				error: {
					name: 'LoginError',
					message: 'Authentication not required'
				}
			};
		}

		sessionStorage.setItem(API_KEY_STORAGE_KEY, apiKey);
		startSession();
		clearPermissionsCache();

		return {
			success: true,
			redirectTo: '/'
		};
	},

	logout: async () => {
		// The session already ended, see onError
		if (isSessionExpired()) {
			return { success: true };
		}

		sessionStorage.removeItem(API_KEY_STORAGE_KEY);
		sessionStorage.removeItem(SESSION_STORAGE_KEY);
		clearPermissionsCache();
		clearProfileCache();

		const userManager = getUserManager();
		if (userManager && (await userManager.getUser())) {
			try {
				// leaves the app, the identity provider returns to the login page
				await userManager.signoutRedirect();
				return { success: true };
			} catch {
				// an identity provider without an end session endpoint can only forget the user locally
				await userManager.removeUser();
			}
		}

		return {
			success: true,
			redirectTo: LOGIN_PATH
		};
	},

	check: async () => {
		checkError = null;

		try {
			const profile = await fetchProfile();

			if (!profile) {
				// 401 - no credentials, or ones which are not accepted anymore
				await expireSession();
				return {
					authenticated: false,
					redirectTo: isSessionExpired() ? SESSION_EXPIRED_PATH : LOGIN_PATH
				};
			}

			// Empty username means no auth required
			if (profile.username) {
				startSession();
			}
			return {
				authenticated: true
			};
		} catch (error) {
			checkError = error instanceof Error ? error.message : null;
			return {
				authenticated: false,
				redirectTo: LOGIN_PATH,
				error: {
					name: 'AuthError',
					message: checkError ?? 'Failed to verify authentication'
				}
			};
		}
	},

	getIdentity: async () => {
		try {
			const profile = await fetchProfile();

			if (!profile || !profile.username) {
				return null;
			}

			return {
				id: profile.username,
				name: profile.username,
				roles: profile.roles
			};
		} catch {
			return null;
		}
	},

	getPermissions: async () => {
		try {
			const profile = await fetchProfile();
			return profile ? profile.roles : null;
		} catch {
			return null;
		}
	},

	onError: async (error: HttpError) => {
		if (error?.statusCode === 401) {
			// A dialog over the old page would keep polling into 401s, so the session ends on a page of its own
			await expireSession();
			return {
				logout: true,
				redirectTo: withReturnTo(isSessionExpired() ? SESSION_EXPIRED_PATH : LOGIN_PATH, currentPath())
			};
		}

		return { error };
	}
};
