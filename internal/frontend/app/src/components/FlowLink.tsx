import { useCan, useList } from '@refinedev/core';
import { Button, Tooltip, Typography } from 'antd';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router-dom';

interface FlowLinkProps {
	flowName: string;
}

interface Flow {
	id: string;
	name: string;
}

export function FlowLink({ flowName }: FlowLinkProps) {
	const { t } = useTranslation();
	const { data: canRead } = useCan({ resource: 'flows', action: 'show' });
	const { data: canEdit } = useCan({ resource: 'flows', action: 'edit' });
	const { result } = useList<Flow>({
		resource: 'flows',
		pagination: { mode: 'off' },
		// without the role, the request would only fail
		queryOptions: { enabled: canRead?.can === true }
	});

	if (!canRead?.can) {
		return <Typography.Text>{flowName}</Typography.Text>;
	}

	const flows = result?.data ?? [];
	const flowExists = flows.some((f) => f.name === flowName);

	if (flowExists) {
		return (
			<Link to={canEdit?.can ? `/flows/edit/${flowName}` : `/flows/show/${flowName}`}>
				<Button type="link" size="small" style={{ padding: 0 }}>
					{flowName}
				</Button>
			</Link>
		);
	}

	return (
		<Tooltip title={t('flows.flowNoLongerExists')}>
			<Button type="link" size="small" style={{ padding: 0 }} disabled>
				{flowName}
			</Button>
		</Tooltip>
	);
}
