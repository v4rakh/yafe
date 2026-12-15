import { getJSON, login, selectOption, uniqueName } from './helpers';
import { expect, test } from '@playwright/test';

test('creates a key with its roles and edits it without losing them', async ({ page, request }) => {
	const name = uniqueName('ci');
	await login(page);
	await page.goto('/keys/create');
	await page.getByLabel('Name').fill(name);
	await selectOption(page, 'Roles', 'flows:read');
	await page.keyboard.press('Escape');
	await page.getByRole('button', { name: 'Save' }).click();

	// shown only here, once
	const dialog = page.getByRole('dialog', { name: 'API key created' });
	const key = (await dialog.locator('div.ant-typography').innerText()).trim();
	expect(key).not.toBe('');
	const headers = { 'X-Api-Key': key };
	expect((await request.get('/api/v1/flows', { headers })).status()).toBe(200);
	expect((await request.get('/api/v1/schedules', { headers })).status()).toBe(403);
	await dialog.getByRole('button', { name: 'Done' }).click();
	await expect(page).toHaveURL(/\/keys(\?|$)/);

	const { id } = ((await getJSON(request, '/api/v1/keys')) as { id: string; name: string }[]).find(
		(k) => k.name === name
	)!;
	await page.goto(`/keys/edit/${id}`);
	await expect(page.getByLabel('Name')).toHaveValue(name);
	await page.getByLabel('Name').fill(`${name}-renamed`);
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page).toHaveURL(/\/keys(\?|$)/);

	expect(await getJSON(request, `/api/v1/keys/${id}`)).toMatchObject({
		name: `${name}-renamed`,
		roles: ['flows:read']
	});
});
