import { cancelJob } from '../providers/dataProvider';
import { StopOutlined } from '@ant-design/icons';
import { useCan } from '@refinedev/core';
import { App, Button, Popconfirm, Tooltip } from 'antd';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';

interface CancelJobButtonProps {
	jobId: string;
	hideText?: boolean;
	size?: 'small' | 'middle' | 'large';
	onSuccess?: () => void;
}

export function CancelJobButton({ jobId, hideText, size, onSuccess }: CancelJobButtonProps) {
	const { t } = useTranslation();
	const { message } = App.useApp();
	const { data: canWrite } = useCan({ resource: 'jobs', action: 'edit' });
	const [loading, setLoading] = useState(false);

	if (!canWrite?.can) {
		return null;
	}

	const handleCancel = async () => {
		setLoading(true);
		try {
			await cancelJob(jobId);
			message.success(t('jobs.canceled', { id: jobId }));
			onSuccess?.();
		} catch (error) {
			message.error(t('jobs.failedToCancel', { error: String(error) }));
		} finally {
			setLoading(false);
		}
	};

	return (
		<Popconfirm
			title={t('jobs.cancelConfirm')}
			okText={t('jobs.cancelJob')}
			cancelText={t('jobs.keepJob')}
			okButtonProps={{ danger: true }}
			onConfirm={handleCancel}>
			<Tooltip title={hideText ? t('jobs.cancelJob') : undefined}>
				<Button type="link" size={size} danger icon={<StopOutlined />} loading={loading}>
					{!hideText && t('jobs.cancelJob')}
				</Button>
			</Tooltip>
		</Popconfirm>
	);
}
