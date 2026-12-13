import { useSelect } from '@refinedev/antd';
import { Form, Input, Select } from 'antd';
import { useTranslation } from 'react-i18next';

// The value is never sent back, so on edit an empty field keeps it
export function SecretFormFields({ isEdit }: { isEdit?: boolean }) {
	const { t } = useTranslation();
	const { selectProps: flowSelectProps } = useSelect({
		resource: 'flows',
		optionLabel: 'name',
		optionValue: 'name'
	});

	return (
		<>
			<Form.Item
				label={t('common.name')}
				name="name"
				extra={isEdit ? undefined : t('secrets.nameHint')}
				rules={[
					{ required: true, message: t('secrets.validation.nameRequired') },
					{ pattern: /^[a-zA-Z0-9_-]{1,100}$/, message: t('secrets.validation.namePattern') }
				]}>
				<Input placeholder="deploy-token" disabled={isEdit} />
			</Form.Item>

			<Form.Item
				label={t('secrets.value')}
				name="value"
				extra={isEdit ? t('secrets.valueKeepHint') : t('secrets.valueHint')}
				rules={isEdit ? [] : [{ required: true, message: t('secrets.validation.valueRequired') }]}>
				<Input.Password autoComplete="new-password" visibilityToggle={!isEdit} />
			</Form.Item>

			<Form.Item label={t('secrets.flows')} name="flows" extra={t('secrets.flowsHint')}>
				<Select {...flowSelectProps} mode="tags" allowClear placeholder={t('form.selectFlow')} />
			</Form.Item>
		</>
	);
}

// Leaves out an empty value, which keeps the stored one
export function secretRequest(values: unknown) {
	const { name, value, flows } = values as { name?: string; value?: string; flows?: string[] };
	return { name, value: value ? value : undefined, flows: flows ?? [] };
}
