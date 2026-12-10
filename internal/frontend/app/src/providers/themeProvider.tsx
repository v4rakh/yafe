import { ConfigProvider, theme } from 'antd';
import { createContext, type ReactNode, useCallback, useContext, useState } from 'react';

const STORAGE_KEY = 'yafe.darkTheme';

interface ThemeContextType {
	isDarkTheme: boolean;
	toggleTheme: () => void;
}

const ThemeContext = createContext<ThemeContextType | undefined>(undefined);

export function ThemeProvider({ children }: { children: ReactNode }) {
	const [isDarkTheme, setIsDarkTheme] = useState(() => localStorage.getItem(STORAGE_KEY) === 'true');

	const toggleTheme = useCallback(() => {
		setIsDarkTheme((prev) => {
			localStorage.setItem(STORAGE_KEY, String(!prev));
			return !prev;
		});
	}, []);

	return (
		<ThemeContext.Provider value={{ isDarkTheme, toggleTheme }}>
			<ConfigProvider
				variant="filled"
				input={{ allowClear: true }}
				theme={{ algorithm: isDarkTheme ? theme.darkAlgorithm : theme.defaultAlgorithm }}>
				{children}
			</ConfigProvider>
		</ThemeContext.Provider>
	);
}

export function useTheme(): ThemeContextType {
	const context = useContext(ThemeContext);
	if (context === undefined) {
		throw new Error('useTheme must be used within ThemeProvider');
	}
	return context;
}
