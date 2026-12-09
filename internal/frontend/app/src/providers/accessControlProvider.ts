import type { AccessControlProvider } from '@refinedev/core';
import { credentialKey, endSession, fetchProfile } from './authProvider';

// Role needed to read a resource, writing needs the :write role
const resourceRoleMap: Record<string, string> = {
	jobs: 'jobs:read',
	flows: 'flows:read',
	schedules: 'schedules:read',
	keys: 'keys:read'
};

const writeActions = new Set(['create', 'edit', 'delete']);

// Cache for permissions to avoid fetching on every check
let cachedPermissions: { roles: string[]; authRequired: boolean } | null = null;
let cacheKey: string | null = null;

async function getPermissions(): Promise<{ roles: string[]; authRequired: boolean }> {
	const currentCacheKey = credentialKey();

	// Return cached if same credentials
	if (cacheKey === currentCacheKey && cachedPermissions !== null) {
		return cachedPermissions;
	}

	try {
		const profile = await fetchProfile();
		if (!profile) {
			// a 401 here would render access denied over the page and drop the page's own 401 handling, see onError
			await endSession();
		}
		// Empty username means no auth required
		cachedPermissions = { roles: profile?.roles ?? [], authRequired: !profile || profile.username !== '' };
	} catch {
		cachedPermissions = { roles: [], authRequired: true };
	}
	cacheKey = currentCacheKey;
	return cachedPermissions;
}

// Clear cache when user logs in/out
export function clearPermissionsCache() {
	cachedPermissions = null;
	cacheKey = null;
}

export const accessControlProvider: AccessControlProvider = {
	can: async ({ resource, action }) => {
		const readRole = resource ? resourceRoleMap[resource] : undefined;
		if (!readRole) {
			return { can: true };
		}

		const { roles, authRequired } = await getPermissions();
		if (!authRequired) {
			return { can: true };
		}

		const role = writeActions.has(action) ? readRole.replace(':read', ':write') : readRole;
		return roles.includes(role) ? { can: true } : { can: false, reason: role };
	},

	options: {
		buttons: {
			enableAccessControl: true,
			hideIfUnauthorized: true
		}
	}
};
