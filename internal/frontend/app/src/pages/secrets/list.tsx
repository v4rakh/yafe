import { PageTitle } from '../../components/PageTitle';
import type { components } from '../../types/api';
import { PlusOutlined } from '@ant-design/icons';
import { CreateButton, List, useTable, EditButton, DeleteButton } from '@refinedev/antd';
import { Result, Table, Space, Tag } from 'antd';
import { useTranslation } from 'react-i18next';

type Secret = components['schemas']['Secret'];

export function SecretList() {
	const { t } = useTranslation();
	const { tableProps, tableQuery } = useTable<Secret>({
		syncWithLocation: true,
		pagination: { mode: 'off' }
	});

	return (
		<List title={<PageTitle title={t('secrets.secrets')} help={t('secrets.help')} />} canCreate={false}>
			<CreateButton type="link" icon={<PlusOutlined />} style={{ marginBottom: 16 }} />
			<Table
				{...tableProps}
				locale={{ emptyText: <Result status="404" title={t('secrets.empty')} /> }}
				rowKey="name">
				<Table.Column dataIndex="name" title={t('common.name')} />
				<Table.Column
					dataIndex="flows"
					title={t('secrets.flows')}
					responsive={['sm', 'md', 'lg', 'xl', 'xxl']}
					render={(flows: string[]) =>
						flows.length === 0 ? t('secrets.noFlows') : flows.map((flow) => <Tag key={flow}>{flow}</Tag>)
					}
				/>
				<Table.Column
					dataIndex="created_by"
					title={t('keys.createdBy')}
					responsive={['lg', 'xl', 'xxl']}
					render={(value: string) => value || t('common.noData')}
				/>
				<Table.Column
					dataIndex="updated_at"
					title={t('secrets.updated')}
					responsive={['md', 'lg', 'xl', 'xxl']}
					render={(value: string) => new Date(value).toLocaleString()}
				/>
				<Table.Column
					title={t('common.actions')}
					align="right"
					render={(_, record: Secret) => (
						<Space>
							<EditButton hideText size="small" type="link" recordItemId={record.name} />
							<DeleteButton
								hideText
								size="small"
								type="link"
								recordItemId={record.name}
								onSuccess={() => tableQuery.refetch()}
								danger
							/>
						</Space>
					)}
				/>
			</Table>
		</List>
	);
}
