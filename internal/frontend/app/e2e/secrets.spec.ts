import { addFlow, createSecret, enqueue, getJSON, login, uniqueName } from './helpers';
import { expect, test } from '@playwright/test';

test('a stored secret reaches only its flow and is masked in the logs', async ({ page, request }) => {
	const secret = uniqueName('token');
	const value = `s3cret-${Date.now()}`;
	const flow = uniqueName('deploy');
	await addFlow(
		request,
		flow,
		`runs-on: host
secrets:
  - name: token
    from:
      store: ${secret}
steps:
  - kind: shell
    cmd: echo "token is \${{ secrets.token }}"
`
	);

	// listed first, it is the one Enter would pick if the search didn't filter
	await addFlow(request, uniqueName('a-decoy'), 'runs-on: host\nsteps:\n  - kind: shell\n    cmd: env\n');

	await login(page);
	await page.goto('/secrets/create');
	await page.getByLabel('Name').fill(secret);
	await page.getByLabel('Value').fill(value);
	await page.getByLabel('Granted to flows').fill(flow);
	// Enter must wait until the search left only this flow
	await expect(page.locator('.ant-select-dropdown:visible .ant-select-item-option')).toHaveCount(1);
	await page.keyboard.press('Enter');
	await page.keyboard.press('Escape');
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page.getByRole('row').filter({ hasText: secret })).toBeVisible();

	const id = await enqueue(request, flow);
	await page.goto(`/jobs/show/${id}`);
	await expect(page.getByText('Done', { exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(page.getByText('token is ***')).toBeVisible();
	await expect(page.getByText(value)).toHaveCount(0);
});

test('changing the value of a secret keeps its grants', async ({ page, request }) => {
	const secret = uniqueName('token');
	const flow = uniqueName('rotate');
	// the step shows the length, which masking leaves alone, to tell which value it got
	await addFlow(
		request,
		flow,
		`runs-on: host
secrets:
  - name: token
    from:
      store: ${secret}
steps:
  - kind: shell
    cmd: echo "length $(printf '%s' '\${{ secrets.token }}' | wc -c)"
`
	);
	await createSecret(request, secret, 'old-v1', [flow]);

	await login(page);
	await page.goto(`/secrets/edit/${secret}`);
	await expect(page.getByLabel('Name')).toHaveValue(secret);
	await page.getByLabel('Value').fill('rotated-value-123');
	await page.getByRole('button', { name: 'Save' }).click();
	await expect(page).toHaveURL(/\/secrets(\?|$)/);
	expect((await getJSON(request, `/api/v1/secrets/${secret}`)).flows).toEqual([flow]);

	const id = await enqueue(request, flow);
	await page.goto(`/jobs/show/${id}`);
	await expect(page.getByText('Done', { exact: true })).toBeVisible({ timeout: 15_000 });
	await expect(page.getByText('length 17')).toBeVisible();
});
