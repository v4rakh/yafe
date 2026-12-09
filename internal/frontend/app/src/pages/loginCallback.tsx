import { clearPermissionsCache } from '../providers/accessControlProvider';
import { clearProfileCache, fetchProfile, startSession } from '../providers/authProvider';
import { getUserManager, LOGIN_PATH } from '../providers/oidc';
import { Spin } from 'antd';
import { useEffect, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router-dom';

// Only paths of this app, so the state can't send the user elsewhere
function safeReturnTo(to: unknown): string {
	return typeof to === 'string' && to.startsWith('/') && !to.startsWith('//') ? to : '/';
}

// The identity provider returns here after signing in
export function LoginCallbackPage() {
	const { t } = useTranslation();
	const navigate = useNavigate();
	// effects run twice in strict mode, and the second callback would fail
	const handled = useRef(false);

	useEffect(() => {
		if (handled.current) {
			return;
		}
		handled.current = true;

		const fail = (error: string) => navigate(LOGIN_PATH, { replace: true, state: { error } });
		const userManager = getUserManager();
		if (!userManager) {
			fail(t('auth.singleSignOnDisabled'));
			return;
		}

		(async () => {
			try {
				const user = await userManager.signinRedirectCallback();
				clearProfileCache();
				clearPermissionsCache();

				const profile = await fetchProfile();
				if (!profile) {
					// usually a token yafe does not accept, e.g. for a different audience
					await userManager.removeUser();
					fail(t('auth.signInRejected'));
					return;
				}

				startSession();
				// a reload drops code and state from the address and starts the app signed in
				window.location.replace(safeReturnTo((user.state as { to?: unknown } | undefined)?.to));
			} catch (error) {
				fail(error instanceof Error ? error.message : t('auth.identityProviderUnreachable'));
			}
		})();
	}, [navigate, t]);

	return <Spin fullscreen size="large" />;
}
