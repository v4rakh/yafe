import { ReloadOutlined } from '@ant-design/icons';
import { Button, Switch, Space, Tooltip, Typography } from 'antd';
import { useTranslation } from 'react-i18next';

const { Text } = Typography;

interface RefreshButtonProps {
	onClick: () => void;
	loading?: boolean;
	autoRefresh?: boolean;
	onAutoRefreshChange?: (enabled: boolean) => void;
}

export function RefreshButton({ onClick, loading, autoRefresh = true, onAutoRefreshChange }: RefreshButtonProps) {
	const { t } = useTranslation();

	return (
		<Space>
			{onAutoRefreshChange && (
				<Space>
					<Text>{t('buttons.autoRefresh')}</Text>
					<Switch
						checked={autoRefresh}
						onChange={onAutoRefreshChange}
						checkedChildren={t('buttons.on')}
						unCheckedChildren={t('buttons.off')}
					/>
				</Space>
			)}
			<Tooltip title={t('buttons.refresh')} placement="bottom">
				<Button
					aria-label={t('buttons.refresh')}
					type="link"
					icon={<ReloadOutlined />}
					onClick={onClick}
					loading={loading}
				/>
			</Tooltip>
		</Space>
	);
}
