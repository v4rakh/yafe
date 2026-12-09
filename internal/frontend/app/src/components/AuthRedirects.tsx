import { AccessDeniedPage } from '../pages/accessDenied';
import { isSessionExpired } from '../providers/authProvider';
import { LOGIN_PATH, SESSION_EXPIRED_PATH, withReturnTo } from '../providers/oidc';
import { useCan } from '@refinedev/core';
import { NavigateToResource } from '@refinedev/react-router';
import { Spin } from 'antd';
import { Navigate, useLocation } from 'react-router-dom';

// Sends signed out users to the login page, or to the session expired page when their session ended
export function AuthFallback() {
	const location = useLocation();
	const to = withReturnTo(
		isSessionExpired() ? SESSION_EXPIRED_PATH : LOGIN_PATH,
		`${location.pathname}${location.search}`
	);
	return <Navigate to={to} replace />;
}

// Opens the first page the user's roles allow
export function HomeRedirect() {
	const checks = [
		{ resource: 'flows', can: useCan({ resource: 'flows', action: 'list' }) },
		{ resource: 'jobs', can: useCan({ resource: 'jobs', action: 'list' }) },
		{ resource: 'schedules', can: useCan({ resource: 'schedules', action: 'list' }) },
		{ resource: 'keys', can: useCan({ resource: 'keys', action: 'list' }) }
	];

	if (checks.some(({ can }) => can.isLoading)) {
		return (
			<div style={{ display: 'flex', justifyContent: 'center', alignItems: 'center', height: '100%' }}>
				<Spin size="large" />
			</div>
		);
	}

	const first = checks.find(({ can }) => can.data?.can);
	return first ? <NavigateToResource resource={first.resource} /> : <AccessDeniedPage noRoles />;
}
