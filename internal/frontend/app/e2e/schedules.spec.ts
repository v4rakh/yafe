import { addFlow, confirmDelete, createSchedule, getJSON, login, selectOption, uniqueName } from './helpers';
import { expect, test } from '@playwright/test';

test('creates, disables and deletes a schedule', async ({ page, request }) => {
	const flow = uniqueName('nightly');
	const name = uniqueName('sched');
	await addFlow(request, flow, 'runs-on: host\nsteps:\n  - kind: shell\n    cmd: echo hi\n');

	await login(page);
	await page.goto('/schedules/create');
	await page.getByLabel('Name').fill(name);
	await selectOption(page, 'Flow', flow);
	await selectOption(page, 'Type', 'Interval');
	await page.getByLabel('Expression').fill('1h');
	await page.getByLabel('Enabled').click();
	await page.getByRole('button', { name: 'Save' }).click();

	const row = page.getByRole('row').filter({ hasText: name });
	await expect(row).toBeVisible();
	expect(await getJSON(request, `/api/v1/schedules/${name}`)).toMatchObject({
		flow,
		type: 'interval',
		expression: '1h',
		enabled: true
	});

	await row.getByRole('switch').click();
	await expect(page.getByText(`Schedule "${name}" disabled`)).toBeVisible();
	expect((await getJSON(request, `/api/v1/schedules/${name}`)).enabled).toBe(false);

	await row.getByRole('button', { name: 'delete' }).click();
	await confirmDelete(page);
	await expect(row).toHaveCount(0);
});

test('editing a schedule keeps its inputs', async ({ page, request }) => {
	const flow = uniqueName('report');
	const name = uniqueName('sched');
	await addFlow(request, flow, 'runs-on: host\nsteps:\n  - kind: shell\n    cmd: echo hi\n');
	await createSchedule(request, name, flow, { target: 'nightly' });

	await login(page);
	await page.goto(`/schedules/edit/${name}`);
	// the form is loaded once it shows the stored expression
	await expect(page.getByLabel('Expression')).toHaveValue('1h');
	await page.getByLabel('Expression').fill('2h');
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page).toHaveURL(/\/schedules(\?|$)/);

	expect(await getJSON(request, `/api/v1/schedules/${name}`)).toMatchObject({
		flow,
		expression: '2h',
		enabled: false,
		inputs: { target: 'nightly' }
	});
});
