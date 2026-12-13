import { LOGIN_PATH } from '../providers/oidc';
import { useTheme } from '../providers/themeProvider';
import {
	LoadingOutlined,
	LogoutOutlined,
	MenuOutlined,
	MoonOutlined,
	SunOutlined,
	UserOutlined
} from '@ant-design/icons';
import { useMenu, useCan, useGetIdentity, useLogout } from '@refinedev/core';
import { Button, Drawer, Grid, Layout, Menu, MenuProps, Tooltip, Typography, theme } from 'antd';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';

const { Header } = Layout;
const { Text } = Typography;

interface MenuItemWithAccess {
	key: string;
	label: React.ReactNode;
	icon?: React.ReactNode;
	resource: string;
	route: string;
	canAccess: boolean;
}

function useMenuItemsWithAccess() {
	const { menuItems } = useMenu();

	// Check access for each resource
	const jobsCan = useCan({ resource: 'jobs', action: 'list' });
	const flowsCan = useCan({ resource: 'flows', action: 'list' });
	const schedulesCan = useCan({ resource: 'schedules', action: 'list' });
	const keysCan = useCan({ resource: 'keys', action: 'list' });
	const secretsCan = useCan({ resource: 'secrets', action: 'list' });

	const accessMap: Record<string, boolean> = {
		jobs: jobsCan.data?.can ?? true,
		flows: flowsCan.data?.can ?? true,
		schedules: schedulesCan.data?.can ?? true,
		keys: keysCan.data?.can ?? true,
		secrets: secretsCan.data?.can ?? true
	};

	const items: MenuItemWithAccess[] = menuItems.map((item) => ({
		key: item.key ?? item.name,
		label: item.label,
		icon: item.icon,
		resource: item.name,
		route: item.route ?? `/${item.name}`,
		canAccess: accessMap[item.name] ?? true
	}));

	return { items };
}

export function AppHeader() {
	const { t } = useTranslation();
	const { items } = useMenuItemsWithAccess();
	const { data: identity } = useGetIdentity<{ name?: string }>();
	const { mutate: logout, isPending: isLoggingOut } = useLogout();

	// Filter items based on access
	const visibleItems = items.filter((item) => item.canAccess);

	const menuItems: MenuProps['items'] = visibleItems.map((item) => ({
		key: item.key,
		icon: item.icon,
		label: <Link to={item.route}>{item.label}</Link>
	}));

	// without authentication there is no user to log out
	if (identity?.name) {
		menuItems.push({
			key: 'menu_logout',
			icon: isLoggingOut ? <LoadingOutlined /> : <LogoutOutlined />,
			label: (
				// white in the dark header, dark inside the drawer, so the colour comes from the menu item
				<Text strong ellipsis style={{ color: 'inherit' }}>
					{identity.name}
				</Text>
			),
			title: t('auth.logout'),
			disabled: isLoggingOut,
			onClick: () => logout()
		});
	}

	return <HeaderBar menuItems={menuItems} />;
}

// without a session, checking access would fail and end the session, so the login pages only link to the login
export function GuestHeader() {
	const { t } = useTranslation();

	return (
		<HeaderBar
			menuItems={[
				{ key: 'menu_login', icon: <UserOutlined />, label: <Link to={LOGIN_PATH}>{t('auth.login')}</Link> }
			]}
		/>
	);
}

function HeaderBar({ menuItems }: { menuItems: MenuProps['items'] }) {
	const { token } = theme.useToken();
	const { t } = useTranslation();
	const screens = Grid.useBreakpoint();
	const [isDrawerOpen, setIsDrawerOpen] = useState(false);
	const { isDarkTheme, toggleTheme } = useTheme();

	// antd would push items of a narrow horizontal menu behind an overflow indicator, so phones get a drawer
	const isPhone = screens.sm === false;

	return (
		<Header style={{ display: 'flex', alignItems: 'center' }}>
			{isPhone ? (
				<>
					<Button
						aria-label={t('menu.open')}
						type="text"
						icon={<MenuOutlined />}
						style={{ color: token.colorTextLightSolid, marginRight: 8 }}
						onClick={() => setIsDrawerOpen(true)}
					/>
					<Drawer
						open={isDrawerOpen}
						onClose={() => setIsDrawerOpen(false)}
						placement="left"
						width={260}
						styles={{ body: { padding: 0 } }}>
						<Menu
							mode="inline"
							selectable={false}
							items={menuItems}
							onClick={() => setIsDrawerOpen(false)}
						/>
					</Drawer>
				</>
			) : null}
			{isPhone ? null : (
				<Menu
					theme="dark"
					mode="horizontal"
					selectable={false}
					items={menuItems}
					style={{ flex: 1, minWidth: 0, borderBottom: 'none' }}
				/>
			)}
			<Tooltip title={isDarkTheme ? t('theme.toggleLight') : t('theme.toggleDark')}>
				<Button
					aria-label={isDarkTheme ? t('theme.toggleLight') : t('theme.toggleDark')}
					type="text"
					icon={isDarkTheme ? <SunOutlined /> : <MoonOutlined />}
					style={{ color: token.colorTextLightSolid, marginLeft: 'auto' }}
					onClick={toggleTheme}
				/>
			</Tooltip>
		</Header>
	);
}
