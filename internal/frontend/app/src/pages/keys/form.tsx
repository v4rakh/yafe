import type { components } from '../../types/api';
import { useGetIdentity } from '@refinedev/core';
import { DatePicker, Form, Input, Select, Typography } from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useTranslation } from 'react-i18next';

type Role = components['schemas']['Role'];

const allRoles: Role[] = [
	'jobs:read',
	'jobs:write',
	'flows:read',
	'flows:write',
	'schedules:read',
	'schedules:write',
	'keys:read',
	'keys:write'
];

// i18next splits keys at ':', so jobs:read is looked up as roleDescriptions.jobs.read
export const roleDescriptionKey = (role: string) => `keys.roleDescriptions.${role.replace(':', '.')}`;

// Fields for creating and editing an API key
export function KeyFormFields() {
	const { t } = useTranslation();
	const { data: identity } = useGetIdentity<{ roles: Role[] }>();

	// yafe rejects roles the user doesn't have; without authentication, there is no identity and no limit
	const options = allRoles.map((role) => ({
		label: role,
		value: role,
		disabled: identity ? !identity.roles.includes(role) : false
	}));

	return (
		<>
			<Form.Item
				label={t('common.name')}
				name="name"
				rules={[
					{ required: true, whitespace: true, message: t('keys.validation.nameRequired') },
					{ max: 100, message: t('keys.validation.nameTooLong') }
				]}>
				<Input placeholder="ci-deploy" />
			</Form.Item>

			<Form.Item label={t('keys.roles')} name="roles" extra={t('keys.rolesHint')}>
				<Select
					mode="multiple"
					options={options}
					allowClear
					optionRender={(option) => (
						<div>
							<div>{option.value}</div>
							<Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'normal' }}>
								{t(roleDescriptionKey(String(option.value)))}
							</Typography.Text>
						</div>
					)}
				/>
			</Form.Item>

			<Form.Item
				label={t('keys.expiresAt')}
				name="expires_at"
				extra={t('keys.expiresAtHint')}
				getValueProps={(value?: string) => ({ value: value ? dayjs(value) : undefined })}
				normalize={(value?: Dayjs | null) => (value ? value.toISOString() : undefined)}>
				<DatePicker showTime disabledDate={(date) => date.isBefore(dayjs(), 'day')} />
			</Form.Item>
		</>
	);
}
