import { type APIRequestContext, type Page, expect } from '@playwright/test';

// The daemon must have a key with every role. TestE2E_WebInterface in cmd/yafe starts one; to run against your own,
// export E2E_BASE_URL and E2E_ADMIN_KEY.
export const adminKey = process.env.E2E_ADMIN_KEY ?? '';
if (!adminKey) {
	throw new Error('E2E_ADMIN_KEY is not set');
}

// The daemon lives for the whole run, so every test names what it creates differently
export function uniqueName(prefix: string): string {
	return `${prefix}-${Date.now().toString(36)}${Math.floor(Math.random() * 1000)}`;
}

export async function submitLogin(page: Page, key: string): Promise<void> {
	await page.getByPlaceholder('Enter your API key').fill(key);
	await page.getByRole('button', { name: 'Login' }).click();
}

// Signs in and waits until the app has left the login page
export async function login(page: Page, key = adminKey): Promise<void> {
	await page.goto('/login');
	await submitLogin(page, key);
	await expect(page).not.toHaveURL(/\/login/);
}

function headers(key: string) {
	return { 'X-Api-Key': key };
}

export async function addFlow(request: APIRequestContext, name: string, content: string): Promise<void> {
	const response = await request.put(`/api/v1/flows/${name}`, { headers: headers(adminKey), data: { content } });
	expect(response.status(), await response.text()).toBe(201);
}

export async function createKey(
	request: APIRequestContext,
	name: string,
	roles: string[]
): Promise<{ id: string; key: string }> {
	const response = await request.post('/api/v1/keys', { headers: headers(adminKey), data: { name, roles } });
	expect(response.status(), await response.text()).toBe(201);
	return response.json();
}

export async function revokeKey(request: APIRequestContext, id: string): Promise<void> {
	const response = await request.delete(`/api/v1/keys/${id}`, { headers: headers(adminKey) });
	expect(response.status(), await response.text()).toBe(204);
}

export async function enqueue(request: APIRequestContext, flow: string): Promise<string> {
	const response = await request.post('/api/v1/jobs', { headers: headers(adminKey), data: { flow } });
	expect(response.status(), await response.text()).toBe(202);
	return (await response.json()).job_id;
}

export async function getJSON(request: APIRequestContext, path: string) {
	const response = await request.get(path, { headers: headers(adminKey) });
	expect(response.status(), await response.text()).toBe(200);
	return response.json();
}

export async function createSchedule(
	request: APIRequestContext,
	name: string,
	flow: string,
	inputs?: Record<string, string>
): Promise<void> {
	const response = await request.post('/api/v1/schedules', {
		headers: headers(adminKey),
		data: { name, flow, type: 'interval', expression: '1h', enabled: false, inputs }
	});
	expect(response.status(), await response.text()).toBe(201);
}

export async function createSecret(
	request: APIRequestContext,
	name: string,
	value: string,
	flows: string[]
): Promise<void> {
	const response = await request.post('/api/v1/secrets', {
		headers: headers(adminKey),
		data: { name, value, flows }
	});
	expect(response.status(), await response.text()).toBe(201);
}

// Confirms the popup of a delete button
export async function confirmDelete(page: Page): Promise<void> {
	await page.getByRole('tooltip').getByRole('button', { name: 'Delete' }).click();
}

// Selects like a keyboard user: the chosen value covers the input, and antd renders only the options in view
export async function selectOption(page: Page, label: string, option: string): Promise<void> {
	const select = page.getByLabel(label);
	await select.focus();
	await select.press('Enter');
	await expect(select).toHaveAttribute('aria-expanded', 'true');
	const item = page.locator('.ant-select-dropdown:visible').getByTitle(option, { exact: true });
	for (let i = 0; i < 200 && !(await item.isVisible()); i++) {
		await page.keyboard.press('ArrowDown');
	}
	await item.click();
}
