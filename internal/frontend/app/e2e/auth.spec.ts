import { adminKey, createKey, login, revokeKey, submitLogin, uniqueName } from './helpers';
import { expect, test } from '@playwright/test';

test('signs in with an API key and out again', async ({ page }) => {
	await page.goto('/login');
	await submitLogin(page, 'wrong-key');
	await expect(page.getByText('Invalid API key').first()).toBeVisible();

	await login(page, adminKey);
	await expect(page).toHaveURL(/\/flows$/);
	const user = page.getByRole('menuitem', { name: 'admin' });
	await expect(user).toBeVisible();

	await user.click();
	await expect(page).toHaveURL(/\/login$/);
	await page.goto('/jobs');
	await expect(page).toHaveURL(/\/login\?to=%2Fjobs$/);
});

test('returns to the page it was on after the session ended', async ({ page, request }) => {
	const { id, key } = await createKey(request, uniqueName('session'), ['jobs:read', 'flows:read']);
	await login(page, key);
	await page.goto('/jobs');
	await expect(page.getByRole('button', { name: 'Reload' })).toBeVisible();

	await revokeKey(request, id);
	// any request with the revoked key ends the session, which a background request can do before the click
	await page
		.getByRole('button', { name: 'Reload' })
		.click({ timeout: 2_000 })
		.catch(() => {});

	await expect(page).toHaveURL(/\/session-expired\?to=%2Fjobs(%3F|$)/);
	await page.getByRole('button', { name: 'Sign in again' }).click();
	await expect(page).toHaveURL(/\/login\?to=%2Fjobs(%3F|$)/);

	await submitLogin(page, adminKey);
	await expect(page).toHaveURL(/\/jobs(\?|$)/);
});

test('tells when logins are rate limited', async ({ page }) => {
	await page.route('**/api/v1/profile', (route) =>
		route.fulfill({ status: 429, json: { error: 'too many requests' } })
	);
	await page.goto('/login');
	await submitLogin(page, adminKey);
	await expect(page.getByRole('alert')).toHaveText('Too many failed logins, try again in a minute');
});
