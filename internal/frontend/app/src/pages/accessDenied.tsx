import { useGo } from '@refinedev/core';
import { Button, Result } from 'antd';
import { useTranslation } from 'react-i18next';

// noRoles: the user can't see any page, so there is no home to go to
export function AccessDeniedPage({ noRoles = false }: { noRoles?: boolean }) {
	const { t } = useTranslation();
	const go = useGo();

	return (
		<Result
			status="403"
			title={t('auth.accessDenied')}
			subTitle={t(noRoles ? 'auth.noRolesMessage' : 'auth.accessDeniedMessage')}
			extra={
				!noRoles && (
					<Button type="primary" onClick={() => go({ to: '/' })}>
						{t('auth.goHome')}
					</Button>
				)
			}
		/>
	);
}
