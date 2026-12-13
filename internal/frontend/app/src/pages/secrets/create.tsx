import { SecretFormFields, secretRequest } from './form';
import type { components } from '../../types/api';
import { Create, useForm } from '@refinedev/antd';
import { Form } from 'antd';

type Secret = components['schemas']['Secret'];

export function SecretCreate() {
	const { formProps, saveButtonProps, onFinish } = useForm<Secret>({ redirect: 'list' });

	return (
		<Create saveButtonProps={saveButtonProps} goBack={null}>
			<Form
				{...formProps}
				layout="vertical"
				initialValues={{ flows: [] }}
				onFinish={(values) => onFinish(secretRequest(values))}>
				<SecretFormFields />
			</Form>
		</Create>
	);
}
