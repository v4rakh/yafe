import { AppBreadcrumb } from './components/AppBreadcrumb';
import { AppHeader, GuestHeader } from './components/AppHeader';
import { AuthFallback, HomeRedirect } from './components/AuthRedirects';
import { ProtectedRoute } from './components/ProtectedRoute';
import { FlowList, FlowCreate, FlowEdit, FlowRun, FlowShow } from './pages/flows';
import { JobList, JobShow } from './pages/jobs';
import { KeyList, KeyCreate, KeyEdit } from './pages/keys';
import { LoginPage } from './pages/login';
import { LoginCallbackPage } from './pages/loginCallback';
import { ScheduleList, ScheduleShow, ScheduleCreate, ScheduleEdit } from './pages/schedules';
import { SecretList, SecretCreate, SecretEdit } from './pages/secrets';
import { SessionExpiredPage } from './pages/sessionExpired';
import { accessControlProvider } from './providers/accessControlProvider';
import { authProvider } from './providers/authProvider';
import { dataProvider } from './providers/dataProvider';
import { useAppNotificationProvider } from './providers/notificationProvider';
import { getAuthConfig, LOGIN_CALLBACK_PATH, LOGIN_PATH, SESSION_EXPIRED_PATH } from './providers/oidc';
import { ThemeProvider } from './providers/themeProvider';
import { CalendarOutlined, ThunderboltOutlined, ApartmentOutlined, KeyOutlined, LockOutlined } from '@ant-design/icons';
import { ThemedLayout, ErrorComponent } from '@refinedev/antd';
import { Refine, Authenticated } from '@refinedev/core';
import routerProvider, { UnsavedChangesNotifier, DocumentTitleHandler } from '@refinedev/react-router';
import { App as AntdApp, Layout, Space, Typography } from 'antd';
import { useMemo } from 'react';
import { useTranslation } from 'react-i18next';
import { BrowserRouter, Routes, Route, Outlet, Navigate } from 'react-router-dom';
import '@refinedev/antd/dist/reset.css';
import './i18n';

const titleSuffix = ' | YaFE';

function Footer() {
	return (
		<Layout.Footer style={{ textAlign: 'center' }}>
			<Space>
				<Typography.Text>&copy; {new Date().getFullYear()}</Typography.Text>
				<Typography.Text>{__APP_VERSION__}</Typography.Text>
			</Space>
		</Layout.Footer>
	);
}

function RefineApp() {
	const notificationProvider = useAppNotificationProvider();
	const { t, i18n } = useTranslation();

	const i18nProvider = useMemo(
		() => ({
			translate: (key: string, options?: Record<string, unknown>) => t(key, options as Record<string, string>),
			changeLocale: (lang: string) => i18n.changeLanguage(lang),
			getLocale: () => i18n.language
		}),
		[t, i18n]
	);

	return (
		<Refine
			routerProvider={routerProvider}
			dataProvider={dataProvider}
			authProvider={authProvider}
			accessControlProvider={accessControlProvider}
			notificationProvider={notificationProvider}
			i18nProvider={i18nProvider}
			resources={[
				{
					name: 'flows',
					list: '/flows',
					show: '/flows/show/:id',
					create: '/flows/create',
					edit: '/flows/edit/:id',
					meta: {
						icon: <ApartmentOutlined />,
						label: t('flows.flows')
					}
				},
				{
					name: 'jobs',
					list: '/jobs',
					show: '/jobs/show/:id',
					meta: {
						icon: <ThunderboltOutlined />,
						label: t('jobs.jobs')
					}
				},
				{
					name: 'schedules',
					list: '/schedules',
					show: '/schedules/show/:id',
					create: '/schedules/create',
					edit: '/schedules/edit/:id',
					meta: {
						icon: <CalendarOutlined />,
						label: t('schedules.schedules')
					}
				},
				{
					name: 'keys',
					list: '/keys',
					create: '/keys/create',
					edit: '/keys/edit/:id',
					meta: {
						icon: <KeyOutlined />,
						label: t('keys.keys'),
						hide: !getAuthConfig().api_keys
					}
				},
				{
					name: 'secrets',
					list: '/secrets',
					create: '/secrets/create',
					edit: '/secrets/edit/:id',
					meta: {
						icon: <LockOutlined />,
						label: t('secrets.secrets'),
						hide: !getAuthConfig().secrets
					}
				}
			]}
			options={{
				syncWithLocation: true,
				breadcrumb: <AppBreadcrumb />,
				warnWhenUnsavedChanges: true,
				disableTelemetry: true,
				reactQuery: {
					clientConfig: {
						defaultOptions: {
							queries: {
								retry: (failureCount, error) =>
									(error as { statusCode?: number }).statusCode !== 401 && failureCount < 3
							}
						}
					}
				}
			}}>
			<Routes>
				<Route
					element={
						<Authenticated key="authenticated-routes" fallback={<AuthFallback />}>
							<ThemedLayout Sider={() => null} Header={AppHeader} Footer={Footer}>
								<Outlet />
							</ThemedLayout>
						</Authenticated>
					}>
					<Route index element={<HomeRedirect />} />

					<Route path="/flows">
						<Route
							index
							element={
								<ProtectedRoute resource="flows">
									<FlowList />
								</ProtectedRoute>
							}
						/>
						<Route
							path="show/:id"
							element={
								<ProtectedRoute resource="flows" action="show">
									<FlowShow />
								</ProtectedRoute>
							}
						/>
						<Route
							path="create"
							element={
								<ProtectedRoute resource="flows" action="create">
									<FlowCreate />
								</ProtectedRoute>
							}
						/>
						<Route
							path="edit/:id"
							element={
								<ProtectedRoute resource="flows" action="edit">
									<FlowEdit />
								</ProtectedRoute>
							}
						/>
						<Route
							path="run/:id"
							element={
								<ProtectedRoute resource="jobs" action="create">
									<FlowRun />
								</ProtectedRoute>
							}
						/>
					</Route>

					<Route path="/jobs">
						<Route
							index
							element={
								<ProtectedRoute resource="jobs">
									<JobList />
								</ProtectedRoute>
							}
						/>
						<Route
							path="show/:id"
							element={
								<ProtectedRoute resource="jobs" action="show">
									<JobShow />
								</ProtectedRoute>
							}
						/>
					</Route>

					<Route path="/schedules">
						<Route
							index
							element={
								<ProtectedRoute resource="schedules">
									<ScheduleList />
								</ProtectedRoute>
							}
						/>
						<Route
							path="show/:id"
							element={
								<ProtectedRoute resource="schedules" action="show">
									<ScheduleShow />
								</ProtectedRoute>
							}
						/>
						<Route
							path="create"
							element={
								<ProtectedRoute resource="schedules" action="create">
									<ScheduleCreate />
								</ProtectedRoute>
							}
						/>
						<Route
							path="edit/:id"
							element={
								<ProtectedRoute resource="schedules" action="edit">
									<ScheduleEdit />
								</ProtectedRoute>
							}
						/>
					</Route>

					{getAuthConfig().api_keys && (
						<Route path="/keys">
							<Route
								index
								element={
									<ProtectedRoute resource="keys">
										<KeyList />
									</ProtectedRoute>
								}
							/>
							<Route
								path="create"
								element={
									<ProtectedRoute resource="keys" action="create">
										<KeyCreate />
									</ProtectedRoute>
								}
							/>
							<Route
								path="edit/:id"
								element={
									<ProtectedRoute resource="keys" action="edit">
										<KeyEdit />
									</ProtectedRoute>
								}
							/>
						</Route>
					)}

					{getAuthConfig().secrets && (
						<Route path="/secrets">
							<Route
								index
								element={
									<ProtectedRoute resource="secrets">
										<SecretList />
									</ProtectedRoute>
								}
							/>
							<Route
								path="create"
								element={
									<ProtectedRoute resource="secrets" action="create">
										<SecretCreate />
									</ProtectedRoute>
								}
							/>
							<Route
								path="edit/:id"
								element={
									<ProtectedRoute resource="secrets" action="edit">
										<SecretEdit />
									</ProtectedRoute>
								}
							/>
						</Route>
					)}

					<Route path="*" element={<ErrorComponent />} />
				</Route>

				<Route
					element={
						<Authenticated
							key="auth-pages"
							fallback={
								<ThemedLayout Sider={() => null} Header={GuestHeader} Footer={Footer}>
									<Outlet />
								</ThemedLayout>
							}>
							<Navigate to="/" replace />
						</Authenticated>
					}>
					<Route path={LOGIN_PATH} element={<LoginPage />} />
					<Route path={SESSION_EXPIRED_PATH} element={<SessionExpiredPage />} />
				</Route>

				{/* Outside of Authenticated, whose check would drop the user being signed in */}
				<Route path={LOGIN_CALLBACK_PATH} element={<LoginCallbackPage />} />
			</Routes>
			<UnsavedChangesNotifier />
			<DocumentTitleHandler
				handler={({ resource, action }) => {
					const resourceLabel = resource?.meta?.label ?? resource?.name ?? '';
					const singularLabel = resourceLabel.replace(/s$/, '');

					switch (action) {
						case 'list':
							return `${resourceLabel} ${titleSuffix}`;
						case 'show':
							return `${singularLabel} Details ${titleSuffix}`;
						case 'edit':
							return `Edit ${singularLabel} ${titleSuffix}`;
						case 'create':
							return `Create ${singularLabel} ${titleSuffix}`;
						default:
							return 'YaFE';
					}
				}}
			/>
		</Refine>
	);
}

export default function App() {
	return (
		<BrowserRouter>
			<ThemeProvider>
				<AntdApp>
					<RefineApp />
				</AntdApp>
			</ThemeProvider>
		</BrowserRouter>
	);
}
