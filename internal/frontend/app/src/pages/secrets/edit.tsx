import { SecretFormFields, secretRequest } from './form';
import type { components } from '../../types/api';
import { Edit, useForm } from '@refinedev/antd';
import { Form } from 'antd';

type Secret = components['schemas']['Secret'];

export function SecretEdit() {
	const { formProps, saveButtonProps, onFinish } = useForm<Secret>({ redirect: 'list' });

	return (
		<Edit saveButtonProps={saveButtonProps} goBack={null}>
			<Form {...formProps} layout="vertical" onFinish={(values) => onFinish(secretRequest(values))}>
				<SecretFormFields isEdit />
			</Form>
		</Edit>
	);
}
