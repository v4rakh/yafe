import { yafeCompletions } from './yafeCompletions';
import { autocompletion } from '@codemirror/autocomplete';
import { yaml } from '@codemirror/lang-yaml';
import CodeMirror from '@uiw/react-codemirror';
import { theme as antdTheme } from 'antd';

interface YamlEditorProps {
	value?: string;
	onChange?: (value: string) => void;
	height?: string;
}

export function YamlEditor({ value, onChange, height = '400px' }: YamlEditorProps) {
	const { token } = antdTheme.useToken();

	return (
		<CodeMirror
			value={value}
			height={height}
			minHeight="200px"
			theme="dark"
			extensions={[yaml(), autocompletion({ override: [yafeCompletions] })]}
			onChange={onChange}
			style={{ border: `1px solid ${token.colorBorder}`, borderRadius: token.borderRadius }}
		/>
	);
}
