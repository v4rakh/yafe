import { getCheckError } from '../providers/authProvider';
import { getUserManager } from '../providers/oidc';
import { KeyOutlined, LoginOutlined } from '@ant-design/icons';
import { useLogin } from '@refinedev/core';
import { Form, Input, Button, Card, Typography, Alert, Space, Spin } from 'antd';
import type { UserManager } from 'oidc-client-ts';
import { type ReactNode, useEffect, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useLocation, useSearchParams } from 'react-router-dom';

const { Title, Text } = Typography;

// With single sign-on, the web interface only signs in at the identity provider; API keys remain for integrations
export function LoginPage() {
	const userManager = getUserManager();
	return userManager ? <SingleSignOn userManager={userManager} /> : <ApiKeyLogin />;
}

function LoginCard({
	error,
	onCloseError,
	children
}: {
	error: string | null;
	onCloseError: () => void;
	children: ReactNode;
}) {
	return (
		<div
			style={{
				height: '100vh',
				display: 'flex',
				justifyContent: 'center',
				alignItems: 'center',
				background: '#f0f2f5'
			}}>
			<Card style={{ width: 400, boxShadow: '0 4px 12px rgba(0,0,0,0.1)' }}>
				<Space direction="vertical" size="large" style={{ width: '100%' }}>
					<div style={{ textAlign: 'center' }}>
						<Title level={2} style={{ marginBottom: 8 }}>
							YaFE
						</Title>
						<Text type="secondary">Yet another Flow Engine</Text>
					</div>

					{error && <Alert message={error} type="error" showIcon closable onClose={onCloseError} />}

					{children}
				</Space>
			</Card>
		</div>
	);
}

function SingleSignOn({ userManager }: { userManager: UserManager }) {
	const { t } = useTranslation();
	const location = useLocation();
	const [searchParams] = useSearchParams();
	// a failed or rejected sign-in comes back from the callback page, a failed check from the auth provider
	const [error, setError] = useState<string | null>(
		() => (location.state as { error?: string } | null)?.error ?? getCheckError()
	);
	// after an error, redirecting right away would send the user straight back here, so it waits to be asked
	const [redirecting, setRedirecting] = useState(error === null);
	// effects run twice in strict mode, which would start a second redirect
	const redirected = useRef(false);
	const to = searchParams.get('to') ?? undefined;

	useEffect(() => {
		if (!redirecting || redirected.current) {
			return;
		}
		redirected.current = true;
		// leaves the app, the callback page returns to where signing in started
		userManager.signinRedirect({ state: { to } }).catch(() => {
			redirected.current = false;
			setRedirecting(false);
			setError(t('auth.identityProviderUnreachable'));
		});
	}, [redirecting, userManager, to, t]);

	if (redirecting) {
		return <Spin fullscreen size="large" />;
	}

	return (
		<LoginCard error={error} onCloseError={() => setError(null)}>
			<Button
				type="primary"
				icon={<LoginOutlined />}
				onClick={() => {
					setError(null);
					setRedirecting(true);
				}}
				block
				size="large"
				autoFocus>
				{t('auth.singleSignOn')}
			</Button>
		</LoginCard>
	);
}

function ApiKeyLogin() {
	const { t } = useTranslation();
	const { mutate: login, isPending } = useLogin<{ apiKey: string }>();
	const [error, setError] = useState<string | null>(getCheckError);

	const onFinish = (values: { apiKey: string }) => {
		setError(null);
		login(values, {
			onError: (err) => {
				setError(err?.message || t('auth.invalidApiKey'));
			}
		});
	};

	return (
		<LoginCard error={error} onCloseError={() => setError(null)}>
			<Form layout="vertical" onFinish={onFinish} autoComplete="off">
				<Form.Item
					name="apiKey"
					label={t('auth.apiKey')}
					rules={[{ required: true, message: t('auth.apiKeyRequired') }]}>
					<Input.Password
						prefix={<KeyOutlined />}
						placeholder={t('auth.apiKeyPlaceholder')}
						size="large"
						autoFocus
					/>
				</Form.Item>

				<Form.Item style={{ marginBottom: 0 }}>
					<Button type="primary" htmlType="submit" loading={isPending} block size="large">
						{t('auth.login')}
					</Button>
				</Form.Item>
			</Form>
		</LoginCard>
	);
}
