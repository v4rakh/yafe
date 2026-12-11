import { roleDescriptionKey } from './form';
import { PageTitle } from '../../components/PageTitle';
import type { components } from '../../types/api';
import { PlusOutlined } from '@ant-design/icons';
import { CreateButton, List, useTable, EditButton, DeleteButton } from '@refinedev/antd';
import { Result, Table, Space, Tag, Tooltip } from 'antd';
import { useTranslation } from 'react-i18next';

type APIKey = components['schemas']['APIKey'];

export function KeyList() {
	const { t } = useTranslation();
	const { tableProps, tableQuery } = useTable<APIKey>({
		syncWithLocation: true,
		pagination: { mode: 'off' }
	});

	return (
		<List title={<PageTitle title={t('keys.keys')} help={t('keys.help')} />} canCreate={false}>
			<CreateButton type="link" icon={<PlusOutlined />} style={{ marginBottom: 16 }} />
			<Table {...tableProps} locale={{ emptyText: <Result status="404" title={t('keys.empty')} /> }} rowKey="id">
				<Table.Column dataIndex="name" title={t('common.name')} />
				<Table.Column
					dataIndex="roles"
					title={t('keys.roles')}
					responsive={['sm', 'md', 'lg', 'xl', 'xxl']}
					render={(roles: string[]) =>
						roles.map((role) => (
							<Tooltip key={role} title={t(roleDescriptionKey(role))}>
								<Tag>{role}</Tag>
							</Tooltip>
						))
					}
				/>
				<Table.Column
					dataIndex="created_by"
					title={t('keys.createdBy')}
					responsive={['lg', 'xl', 'xxl']}
					render={(value: string) => value || t('common.noData')}
				/>
				<Table.Column
					dataIndex="created_at"
					title={t('common.created')}
					responsive={['lg', 'xl', 'xxl']}
					render={(value: string) => new Date(value).toLocaleString()}
				/>
				<Table.Column
					dataIndex="expires_at"
					title={t('keys.expiresAt')}
					responsive={['md', 'lg', 'xl', 'xxl']}
					render={(value?: string) => {
						if (!value) {
							return t('keys.never');
						}
						const expiresAt = new Date(value);
						return expiresAt <= new Date() ? (
							<Tag color="red">{t('keys.expired')}</Tag>
						) : (
							expiresAt.toLocaleString()
						);
					}}
				/>
				<Table.Column
					title={t('common.actions')}
					align="right"
					render={(_, record: APIKey) => (
						<Space>
							<EditButton hideText size="small" type="link" recordItemId={record.id} />
							<DeleteButton
								hideText
								size="small"
								type="link"
								recordItemId={record.id}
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
