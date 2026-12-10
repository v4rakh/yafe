import { HomeOutlined } from '@ant-design/icons';
import { useBreadcrumb } from '@refinedev/core';
import { Breadcrumb } from 'antd';
import { Link } from 'react-router-dom';

// refine's own breadcrumb hides on list pages and only shows home with a resource at "/"
// pages without a resource, like the login, pass their label
export function AppBreadcrumb({ label }: { label?: string }) {
	const { breadcrumbs } = useBreadcrumb();
	const shown: { label: string; href?: string }[] = label ? [{ label }] : breadcrumbs;

	const items = [
		{
			key: 'home',
			title: (
				<Link to="/">
					<HomeOutlined />
				</Link>
			)
		},
		...shown.map(({ label, href }, i) => ({
			key: label,
			title: href && i < shown.length - 1 ? <Link to={href}>{label}</Link> : label
		}))
	];

	return <Breadcrumb items={items} />;
}
