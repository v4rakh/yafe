import { QuestionCircleOutlined } from '@ant-design/icons';
import { Button, Tooltip, Typography } from 'antd';

// refine only styles string titles, so this repeats its level and margin
export function PageTitle({ title, help }: { title: string; help: string }) {
	return (
		<Typography.Title level={4} style={{ marginBottom: 0 }}>
			{title}
			<Tooltip placement="bottom" title={help}>
				<Button aria-label={help} icon={<QuestionCircleOutlined />} type="link" />
			</Tooltip>
		</Typography.Title>
	);
}
