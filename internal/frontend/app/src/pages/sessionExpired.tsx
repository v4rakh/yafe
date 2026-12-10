import { AppBreadcrumb } from '../components/AppBreadcrumb';
import { LOGIN_PATH, withReturnTo } from '../providers/oidc';
import { Button, Result } from 'antd';
import { useTranslation } from 'react-i18next';
import { useNavigate, useSearchParams } from 'react-router-dom';

export function SessionExpiredPage() {
	const { t } = useTranslation();
	const navigate = useNavigate();
	const [searchParams] = useSearchParams();

	return (
		<>
			<AppBreadcrumb label={t('auth.sessionExpired')} />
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
		</>
	);
}
