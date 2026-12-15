import { defineConfig } from '@playwright/test';

// Runs against a yafe daemon that serves this web interface, started by TestE2E_WebInterface in cmd/yafe or by hand.
// See e2e/helpers.ts for the environment it expects.
export default defineConfig({
	testDir: './e2e',
	// one daemon for all tests, which run one at a time so they don't wait for each other's jobs
	workers: 1,
	forbidOnly: true,
	reporter: 'list',
	use: {
		baseURL: process.env.E2E_BASE_URL,
		// the nix devShell provides chromium only, without the headless shell
		channel: 'chromium',
		trace: 'retain-on-failure'
	}
});
