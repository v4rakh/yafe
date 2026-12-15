import { addFlow, enqueue, login, uniqueName } from './helpers';
import { expect, test } from '@playwright/test';

test('shows why a job failed', async ({ page, request }) => {
	const flow = uniqueName('fail');
	await addFlow(request, flow, 'runs-on: host\nsteps:\n  - kind: shell\n    cmd: echo before failing; exit 3\n');
	const id = await enqueue(request, flow);

	await login(page);
	await page.goto(`/jobs/show/${id}`);
	await expect(page.getByText('Failed', { exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(page.getByText('exit status 3')).toBeVisible();
	await expect(page.getByText('before failing')).toBeVisible();
});

test('cancels a running job', async ({ page, request }) => {
	const flow = uniqueName('slow');
	await addFlow(request, flow, 'runs-on: host\nsteps:\n  - kind: shell\n    cmd: sleep 60\n');
	const id = await enqueue(request, flow);

	await login(page);
	await page.goto(`/jobs/show/${id}`);
	await expect(page.getByText('Running', { exact: true })).toBeVisible({ timeout: 15_000 });
	await page.getByRole('button', { name: 'Cancel job' }).click();
	await page.getByRole('tooltip').getByRole('button', { name: 'Cancel job' }).click();

	await expect(page.getByText('Failed', { exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(page.getByText('canceled').first()).toBeVisible();
});
