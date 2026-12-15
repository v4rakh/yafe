import { addFlow, confirmDelete, createSchedule, getJSON, login, uniqueName } from './helpers';
import { expect, test } from '@playwright/test';

const greetFlow = `runs-on: host
steps:
  - kind: shell
    cmd: echo "hello $YAFE_INPUT_NAME"
`;

test('creates a flow in the editor and runs it with inputs', async ({ page }) => {
	const name = uniqueName('greet');
	await login(page);
	await page.goto('/flows/create');
	await page.getByLabel('Name').fill(name);
	await page.locator('.cm-content').fill(greetFlow);
	await page.getByRole('button', { name: 'Save' }).click();

	const row = page.getByRole('row').filter({ hasText: name });
	await expect(row).toBeVisible();
	await row.locator(`a[href="/flows/run/${name}"]`).click();

	await page.getByRole('button', { name: 'Add Input' }).click();
	await page.getByPlaceholder('Key').fill('name');
	await page.getByPlaceholder('Value').fill('browser');
	await page.getByRole('button', { name: 'Run' }).click();

	await expect(page).toHaveURL(/\/jobs\/show\//);
	await expect(page.getByText('Done', { exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(page.getByText('hello browser')).toBeVisible();
});

test('edits a flow, renames it with its schedules and deletes it', async ({ page, request }) => {
	const name = uniqueName('edit');
	const renamed = uniqueName('renamed');
	const schedule = uniqueName('sched');
	await addFlow(request, name, greetFlow);
	await createSchedule(request, schedule, name);

	await login(page);
	await page.goto(`/flows/edit/${name}`);
	const changed = greetFlow.replace('hello', 'goodbye');
	await page.locator('.cm-content').fill(changed);
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page).toHaveURL(/\/flows(\?|$)/);
	expect((await getJSON(request, `/api/v1/flows/${name}`)).content).toBe(changed);

	await page.goto(`/flows/edit/${name}`);
	await page.getByRole('button', { name: 'Rename Flow' }).click();
	await page.getByPlaceholder('Enter new flow name').fill(renamed);
	await page.getByRole('button', { name: 'check Rename' }).click();
	await expect(page).toHaveURL(new RegExp(`/flows/edit/${renamed}$`));
	expect((await getJSON(request, `/api/v1/schedules/${schedule}`)).flow).toBe(renamed);

	await page.goto('/flows');
	const row = page.getByRole('row').filter({ hasText: renamed });
	await row.getByRole('button', { name: 'delete' }).click();
	await confirmDelete(page);
	await expect(row).toHaveCount(0);
	expect(await getJSON(request, '/api/v1/flows')).not.toContain(renamed);
});

test('keeps the form when saving fails', async ({ page }) => {
	await page.route('**/api/v1/flows/*', (route) =>
		route.request().method() === 'PUT'
			? route.fulfill({ status: 500, json: { error: 'disk full' } })
			: route.fallback()
	);
	const name = uniqueName('broken');
	await login(page);
	await page.goto('/flows/create');
	await page.getByLabel('Name').fill(name);
	await page.getByRole('button', { name: 'Save' }).click();

	await expect(page.getByText('disk full').first()).toBeVisible();
	await expect(page).toHaveURL(/\/flows\/create$/);
	await expect(page.getByLabel('Name')).toHaveValue(name);
});
