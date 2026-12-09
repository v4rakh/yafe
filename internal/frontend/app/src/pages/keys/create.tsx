import { KeyFormFields } from './form';
import type { components } from '../../types/api';
import { Create, useForm } from '@refinedev/antd';
import { useNavigation } from '@refinedev/core';
import { Alert, Button, Form, Modal, Typography } from 'antd';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

type CreateAPIKeyResponse = components['schemas']['CreateAPIKeyResponse'];

export function KeyCreate() {
	const { t } = useTranslation();
	const { list } = useNavigation();
	const [createdKey, setCreatedKey] = useState<string | null>(null);
	const { formProps, saveButtonProps } = useForm<CreateAPIKeyResponse>({
		// the key is only shown once, so it stays on this page until it was noted
		redirect: false,
		onMutationSuccess: ({ data }) => setCreatedKey(data.key)
	});

	return (
		<Create saveButtonProps={saveButtonProps} goBack={null}>
			<Form {...formProps} layout="vertical" initialValues={{ roles: [] }}>
				<KeyFormFields />
			</Form>

			<Modal
				open={createdKey !== null}
				title={t('keys.created')}
				closable={false}
				maskClosable={false}
				footer={
					<Button type="primary" onClick={() => list('keys')}>
						{t('keys.done')}
					</Button>
				}>
				<Alert type="warning" showIcon message={t('keys.shownOnce')} style={{ marginBottom: 16 }} />
				<Typography.Paragraph copyable style={{ fontFamily: 'monospace', wordBreak: 'break-all' }}>
					{createdKey}
				</Typography.Paragraph>
			</Modal>
		</Create>
	);
}
