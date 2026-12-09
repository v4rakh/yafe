import { LOGIN_PATH, withReturnTo } from '../providers/oidc';
import { Button, Result } from 'antd';
import { useTranslation } from 'react-i18next';
import { useNavigate, useSearchParams } from 'react-router-dom';

// Shown instead of the old page, which would keep polling into 401s
export function SessionExpiredPage() {
	const { t } = useTranslation();
	const navigate = useNavigate();
	const [searchParams] = useSearchParams();

	return (
		<div style={{ height: '100vh', display: 'flex', justifyContent: 'center', alignItems: 'center' }}>
			<Result
				status="warning"
				title={t('auth.sessionExpired')}
				subTitle={t('auth.sessionExpiredMessage')}
				extra={
					<Button
						type="primary"
						autoFocus
						onClick={() => navigate(withReturnTo(LOGIN_PATH, searchParams.get('to')), { replace: true })}>
						{t('auth.signInAgain')}
					</Button>
				}
			/>
		</div>
	);
}
