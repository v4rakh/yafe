import { HomeOutlined } from '@ant-design/icons';
import { useBreadcrumb } from '@refinedev/core';
import { Breadcrumb } from 'antd';
import { Link } from 'react-router-dom';

// refine's own breadcrumb hides on list pages and only shows home with a resource at "/"
export function AppBreadcrumb() {
	const { breadcrumbs } = useBreadcrumb();

	const items = [
		{
			key: 'home',
			title: (
				<Link to="/">
					<HomeOutlined />
				</Link>
			)
		},
		...breadcrumbs.map(({ label, href }, i) => ({
			key: label,
			title: href && i < breadcrumbs.length - 1 ? <Link to={href}>{label}</Link> : label
		}))
	];

	return <Breadcrumb items={items} />;
}
