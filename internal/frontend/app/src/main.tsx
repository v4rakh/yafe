import App from './App';
import { endSession } from './providers/authProvider';
import { getUserManager, loadAuthConfig } from './providers/oidc';
import React from 'react';
import ReactDOM from 'react-dom/client';

loadAuthConfig().then(() => {
	// fires when renewing the access token failed, so the session ended
	getUserManager()?.events.addAccessTokenExpired(endSession);

	// eslint-disable-next-line @typescript-eslint/no-non-null-assertion
	ReactDOM.createRoot(document.getElementById('root')!).render(
		<React.StrictMode>
			<App />
		</React.StrictMode>
	);
});
