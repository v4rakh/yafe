import { createKey, login, uniqueName } from './helpers';
import { expect, test } from '@playwright/test';

test('a read-only key sees no write actions and cannot open their pages', async ({ page, request }) => {
	const { key } = await createKey(request, uniqueName('reader'), ['flows:read', 'jobs:read']);
	await login(page, key);
	await expect(page).toHaveURL(/\/flows(\?|$)/);

	const menu = page.getByRole('banner');
	await expect(menu.getByRole('link', { name: 'Flows' })).toBeVisible();
	await expect(menu.getByRole('link', { name: 'Jobs' })).toBeVisible();
	await expect(menu.getByRole('link', { name: 'Schedules' })).toHaveCount(0);
	await expect(menu.getByRole('link', { name: 'API Keys' })).toHaveCount(0);
	await expect(menu.getByRole('link', { name: 'Secrets' })).toHaveCount(0);
	await expect(page.locator('a[href^="/flows/run/"]')).toHaveCount(0);

	for (const path of ['/flows/create', '/flows/run/anything', '/schedules', '/keys']) {
		await page.goto(path);
		await expect(page.getByText('Access Denied'), path).toBeVisible();
	}
});
