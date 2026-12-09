import { KeyFormFields } from './form';
import type { components } from '../../types/api';
import { Edit, useForm } from '@refinedev/antd';
import { Form } from 'antd';

type APIKey = components['schemas']['APIKey'];

export function KeyEdit() {
	const { formProps, saveButtonProps } = useForm<APIKey>({
		redirect: 'list'
	});

	return (
		<Edit saveButtonProps={saveButtonProps} goBack={null}>
			<Form {...formProps} layout="vertical">
				<KeyFormFields />
			</Form>
		</Edit>
	);
}
