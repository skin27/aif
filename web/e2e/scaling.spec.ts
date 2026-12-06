// Slice 4 against the mock: the scale control of a tile, a singleton that
// refuses a second instance, the bounds in the sidebar, rollouts that
// progress, complete or revert, the instance list, a scale proposal of the
// assistant, and the keyboard. Uses the hooks of the mock and is skipped
// against a real Factory; scaling-core.spec.ts holds what runs against one.

import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import process from 'node:process';
import { ask, card, dock } from './assistant.ts';
import { sidebar } from './design.ts';
import { openFleet, tile } from './tiles.ts';

test.skip(Boolean(process.env.AIF_BASE_URL), 'needs the hooks of the mock');

async function hook(request: APIRequestContext, path: string, data: object = {}) {
	const response = await request.post(`/__mock/${path}`, { data });
	expect(response.ok(), `/__mock/${path}`).toBe(true);
}

async function api(request: APIRequestContext, method: 'post' | 'put', path: string, data: object) {
	const response = await request[method](`/api/integrations/${path}`, { data });
	expect(response.ok(), `${method} ${path}`).toBe(true);
}

test.beforeEach(async ({ request }) => {
	await hook(request, 'reset');
});

function scale(page: Page, id: string) {
	const control = tile(page, id).getByTestId('scale');
	return {
		control,
		value: control.getByRole('spinbutton'),
		less: control.getByTestId('scale-less'),
		more: control.getByTestId('scale-more')
	};
}

test.describe('the scale control', () => {
	test('scales up and down within the bounds, and the tile follows the instances', async ({ page }) => {
		await openFleet(page);
		const orders = tile(page, 'orders');
		const { value, less, more } = scale(page, 'orders');
		await expect(value).toHaveText('1');
		await expect(value).toHaveAttribute('aria-valuemin', '1');
		await expect(value).toHaveAttribute('aria-valuemax', '5');
		await expect(less).toBeDisabled();

		await more.click();
		await expect(value).toHaveText('2');
		await more.click();
		await expect(value).toHaveText('3');
		await expect(orders.getByTestId('replicas')).toHaveText('3/3 ready');
		await expect(scale(page, 'orders').control).not.toHaveAttribute('data-pending');

		await less.click();
		await expect(value).toHaveText('2');
		await expect(orders.getByTestId('replicas')).toHaveText('2/2 ready');

		// Up to the most, and no further.
		for (const next of ['3', '4', '5']) {
			await more.click();
			await expect(value).toHaveText(next);
		}
		await expect(more).toBeDisabled();
		await expect(orders.getByTestId('replicas')).toHaveText('5/5 ready');
		await expect(orders.getByTestId('scale-problem')).toHaveCount(0);
	});

	test('a singleton shows its one instance, disabled, with the reason', async ({ page }) => {
		await openFleet(page);
		const { control, value, less, more } = scale(page, 'ticker');

		await expect(value).toHaveText('1');
		await expect(value).toHaveAttribute('aria-disabled', 'true');
		await expect(less).toBeDisabled();
		await expect(more).toBeDisabled();
		await expect(control).toContainText('singleton');
		await expect(control).toHaveAttribute('title', 'It runs one instance only: flow main, source tick (timer).');
		await expect(value).toHaveAccessibleDescription('It runs one instance only: flow main, source tick (timer).');

		// Pressed anyway, nothing is asked.
		let asked = false;
		await page.route('**/api/integrations/ticker/scale', (route) => {
			asked = true;
			return route.continue();
		});
		await value.focus();
		await page.keyboard.press('ArrowUp');
		await expect(value).toHaveText('1');
		expect(asked).toBe(false);
	});

	test('a refusal says its detail at the control: 409 singleton, 400 out-of-bounds', async ({ page, request }) => {
		await openFleet(page);
		const orders = tile(page, 'orders');

		await hook(request, 'fail-next', {
			route: 'scale',
			status: 409,
			title: 'Conflict',
			code: 'singleton',
			detail: 'Orders intake runs one instance only: flow intake, source tick (timer).'
		});
		await scale(page, 'orders').more.click();
		const problem = orders.getByTestId('scale-problem');
		await expect(problem).toHaveAttribute('role', 'alert');
		await expect(problem).toHaveAttribute('data-code', 'singleton');
		await expect(problem).toContainText('Scale did not work: Conflict');
		await expect(problem).toContainText('runs one instance only: flow intake, source tick (timer).');
		// The number goes back to what the Factory says.
		await expect(scale(page, 'orders').value).toHaveText('1');

		await hook(request, 'fail-next', {
			route: 'scale',
			status: 400,
			title: 'Bad Request',
			code: 'out-of-bounds',
			detail: '2 is outside the bounds of Orders intake: 1 to 1.'
		});
		await scale(page, 'orders').more.click();
		await expect(problem).toHaveAttribute('data-code', 'out-of-bounds');
		await expect(problem).toContainText('2 is outside the bounds of Orders intake: 1 to 1.');

		await orders.getByRole('button', { name: 'Dismiss the scale problem of Orders intake' }).click();
		await expect(problem).toHaveCount(0);
		await scale(page, 'orders').more.click();
		await expect(orders.getByTestId('replicas')).toHaveText('2/2 ready');
	});

	test('keeps the number across Stop and Play', async ({ page }) => {
		await openFleet(page);
		const orders = tile(page, 'orders');
		await scale(page, 'orders').more.click();
		await expect(orders.getByTestId('replicas')).toHaveText('2/2 ready');

		await orders.locator('button.command').click();
		await expect(orders).toHaveAttribute('data-state', 'stopped');
		await expect(orders.getByTestId('replicas')).toHaveText('0/0 ready');
		await expect(scale(page, 'orders').value).toHaveText('2');

		await orders.locator('button.command').click();
		await expect(orders).toHaveAttribute('data-state', 'running');
		await expect(orders.getByTestId('replicas')).toHaveText('2/2 ready');
	});
});

test.describe('a Factory of slice 3', () => {
	test('sends no scaling: no control, no rollout, nothing missing in the sidebar, no error', async ({ page, request }) => {
		const errors: string[] = [];
		page.on('pageerror', (error) => errors.push(error.message));
		const { integrations } = (await (await request.get('/api/integrations')).json()) as { integrations: Record<string, unknown>[] };
		const old = integrations.map(({ scaling: _scaling, rollout: _rollout, ...rest }) => rest);
		// A stream of one snapshot without scaling; the page reconnects to the same.
		await page.route('**/api/events', (route) =>
			route.fulfill({
				status: 200,
				headers: { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store' },
				body: `event: fleet.snapshot\ndata: ${JSON.stringify({ at: new Date().toISOString(), integrations: old })}\n\n`
			})
		);
		await page.route('**/api/integrations/orders', async (route) => {
			const { scaling: _scaling, rollout: _rollout, ...rest } = (await (await route.fetch()).json()) as Record<string, unknown>;
			await route.fulfill({ json: rest });
		});

		await page.goto('/');
		await expect(tile(page, 'orders')).toBeVisible();
		await expect(page.getByTestId('scale')).toHaveCount(0);
		await expect(tile(page, 'orders').getByTestId('replicas')).toHaveText('1/1 ready');
		await expect(page.getByTestId('rollout-progress')).toHaveCount(0);

		await page.goto('/i/orders');
		await expect(sidebar(page).getByTestId('scaling-absent')).toHaveText('The Factory does not say how this integration scales.');
		expect(errors).toEqual([]);
	});
});

test.describe('the bounds in the sidebar', () => {
	test('edited, the tile follows: the number is brought within them and cannot step out', async ({ page, request }) => {
		await api(request, 'post', 'orders/scale', { replicas: 4 });
		await page.goto('/i/orders');
		const section = sidebar(page).getByTestId('scaling');
		await expect(section.getByTestId('scaling-class')).toContainText('Scalable');
		await expect(section.getByTestId('scaling-min')).toHaveValue('1');
		await expect(section.getByTestId('scaling-max')).toHaveValue('5');
		await expect(section.getByTestId('scaling-save')).toBeDisabled();

		await section.getByTestId('scaling-max').fill('2');
		await section.getByTestId('scaling-save').click();
		await expect(section.getByTestId('scaling-done')).toHaveText('Bounds set.');
		await expect(section.getByTestId('scaling-max')).toHaveValue('2');
		await expect(section.getByTestId('scaling-wanted')).toContainText('2 instances wanted.');

		await page.getByRole('link', { name: 'Factory' }).click();
		const { value, more } = scale(page, 'orders');
		await expect(value).toHaveText('2');
		await expect(value).toHaveAttribute('aria-valuemax', '2');
		await expect(more).toBeDisabled();
		await expect(tile(page, 'orders').getByTestId('replicas')).toHaveText('2/2 ready');
	});

	test('what is wrong is said at the field, as typed and as refused: a singleton refuses a second instance', async ({ page }) => {
		await page.goto('/i/orders');
		const section = sidebar(page).getByTestId('scaling');
		await section.getByTestId('scaling-min').fill('4');
		await section.getByTestId('scaling-max').fill('2');
		await section.getByTestId('scaling-save').click();
		await expect(section.getByTestId('scaling-max-error')).toHaveText('The most is at least the least (4).');
		await expect(section.getByTestId('scaling-max')).toHaveAttribute('aria-invalid', 'true');
		await expect(section.getByTestId('scaling-max')).toBeFocused();
		await expect(section.getByTestId('scaling-max')).toHaveAccessibleDescription('The most is at least the least (4).');

		await page.goto('/i/ticker');
		const ticker = sidebar(page).getByTestId('scaling');
		await expect(ticker.getByTestId('scaling-class')).toContainText('Singleton');
		await expect(ticker.getByTestId('scaling-reason')).toHaveText('It runs one instance only: flow main, source tick (timer).');
		await ticker.getByTestId('scaling-max').fill('3');
		await ticker.getByTestId('scaling-save').click();
		const refused = ticker.getByTestId('scaling-max-error');
		await expect(refused).toContainText('The integration is a singleton');
		await expect(refused).toContainText('Ticker runs one instance only: flow main, source tick (timer).');
		await expect(ticker.getByTestId('scaling-max')).toBeFocused();
		await expect(ticker.getByTestId('scaling-max')).toHaveValue('3');
	});
});

test.describe('rollouts', () => {
	test('a deploy progresses one instance at a time on the tile, and completes', async ({ page, request }) => {
		test.setTimeout(60_000);
		await api(request, 'post', 'orders/scale', { replicas: 3 });
		await hook(request, 'integrations/orders/version', { message: 'slower' });
		await openFleet(page);
		const orders = tile(page, 'orders');
		await expect(orders.getByTestId('replicas')).toHaveText('3/3 ready');

		await api(request, 'post', 'orders/deploy', { version: 2 });
		const progress = orders.getByTestId('rollout-progress');
		await expect(progress).toContainText('v1 → v2');
		await expect(progress).toContainText('1 of 3', { timeout: 15_000 });
		await expect(progress).toContainText('2 of 3', { timeout: 15_000 });
		// Never fewer ready than wanted while it rolls.
		await expect(orders.getByTestId('replicas')).toHaveText('3/3 ready');
		await expect(progress).toHaveCount(0, { timeout: 20_000 });
		await expect(orders.getByTestId('deployed-version')).toHaveText('v2');
		await expect(orders.getByTestId('rollout-reason')).toHaveCount(0);

		// The sidebar remembers it, as seen complete.
		await orders.getByRole('link', { name: 'Orders intake' }).click();
		await page.getByTestId('tab-version').click();
		const rollout = sidebar(page).getByTestId('rollout');
		await expect(rollout).toHaveAttribute('data-phase', 'complete');
		await expect(rollout.getByTestId('rollout-versions')).toContainText('v1');
		await expect(rollout.getByTestId('rollout-versions')).toContainText('v2');
		await expect(rollout).toContainText('Seen complete');
	});

	test('a deploy that reverts says why on the tile and in the sidebar, as text, until the next deploy', async ({ page, request }) => {
		const reason = 'v2 was not ready within 2m: runtime exited with status 1: <b>boom</b>';
		await hook(request, 'integrations/orders/version', {});
		await hook(request, 'integrations/orders/revert-next', { reason, afterMs: 2500 });
		await openFleet(page);
		const orders = tile(page, 'orders');

		await api(request, 'post', 'orders/deploy', { version: 2 });
		await expect(orders.getByTestId('rollout-progress')).toContainText('v1 → v2');
		const shown = orders.getByTestId('rollout-reason');
		await expect(shown).toHaveText(`v2 was reverted, back to v1: ${reason}`);
		await expect(shown.locator('*')).toHaveCount(0);
		await expect(orders.getByTestId('deployed-version')).toHaveText('v1');
		await expect(orders.getByTestId('saved-mark')).toHaveText('v2 saved');

		await orders.getByRole('link', { name: 'Orders intake' }).click();
		await page.getByTestId('tab-version').click();
		const rollout = sidebar(page).getByTestId('rollout');
		await expect(rollout).toHaveAttribute('data-phase', 'reverted');
		await expect(rollout.getByTestId('rollout-phase')).toHaveText('Reverted');
		await expect(rollout.getByTestId('rollout-why')).toHaveText(reason);
		await expect(rollout.getByTestId('rollout-ended')).not.toBeEmpty();

		// The next deploy ends it.
		await api(request, 'post', 'orders/deploy', { version: 2 });
		await expect(rollout).toHaveAttribute('data-phase', /progressing|complete/);
		await page.getByRole('link', { name: 'Factory' }).click();
		await expect(tile(page, 'orders').getByTestId('rollout-reason')).toHaveCount(0);
	});

	test('the instance list shows the versions of both during a rollout', async ({ page, request }) => {
		await api(request, 'post', 'orders/scale', { replicas: 2 });
		await hook(request, 'integrations/orders/version', {});
		await page.goto('/i/orders?tab=instances');
		const list = sidebar(page).getByTestId('instance');
		await expect(list).toHaveCount(2);
		await expect(list.getByTestId('instance-version')).toHaveText(['v1', 'v1']);
		await expect(list.first().getByTestId('instance-node')).not.toHaveText('–');
		await expect(list.first().getByTestId('instance-restarts')).toHaveText('0');
		await expect(list.first().getByTestId('instance-state')).toHaveText('Ready');

		await api(request, 'post', 'orders/deploy', { version: 2 });
		await expect(sidebar(page).getByTestId('instances-rollout')).toContainText('Rolling out from version 1 to version 2');
		const fresh = sidebar(page).locator('[data-testid="instance"][data-version="2"]');
		await expect(fresh.first()).toBeVisible();
		await expect(fresh.first()).toHaveAttribute('data-new', '');
		await expect(fresh.first()).toContainText('new');
		await expect(sidebar(page).locator('[data-testid="instance"][data-version="1"]').first()).toBeVisible();
		// Newest version first.
		await expect(list.first()).toHaveAttribute('data-version', '2');

		await expect(list.getByTestId('instance-version')).toHaveText(['v2', 'v2'], { timeout: 20_000 });
		await expect(sidebar(page).getByTestId('instances-rollout')).toHaveCount(0);
	});
});

test.describe('the assistant', () => {
	test('"scale orders to 3": the card with the replicas and the scaling; approved, the instances grow', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'scale orders to 3');

		const proposal = card(dock(page));
		await expect(proposal).toHaveAttribute('data-status', 'pending');
		await expect(proposal.getByTestId('card-title')).toHaveText('Scale Orders intake to 3 (from 1)');
		await expect(proposal.getByTestId('card-state')).toContainText('Running');
		await expect(proposal.getByTestId('card-state')).toContainText('1 of 1 ready');
		await expect(proposal.getByTestId('card-replicas')).toHaveText(/1\s*→\s*to\s*3/);
		await expect(proposal.getByTestId('card-scaling')).toContainText('Scalable, 1 to 5');
		await expect(proposal.getByTestId('card-singleton')).toHaveCount(0);
		// Nothing of a deploy: no validation, no capabilities.
		await expect(proposal.getByTestId('card-validation')).toHaveCount(0);
		await expect(proposal.getByTestId('card-capabilities')).toHaveCount(0);

		await proposal.getByTestId('approve').click();
		await expect(proposal).toHaveAttribute('data-status', 'executed');
		await expect(proposal.getByTestId('card-outcome')).toContainText('Orders intake runs 3 instances now.');
		await expect(tile(page, 'orders').getByTestId('replicas')).toHaveText('3/3 ready');
		await expect(scale(page, 'orders').value).toHaveText('3');
	});

	test('a singleton gets no proposal, and the assistant says why', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'scale ticker to 2');
		await expect(card(dock(page))).toHaveCount(0);
		await expect(dock(page).locator('[data-role="assistant"]').last()).toContainText('is a singleton');
	});
});

test.describe('the keyboard', () => {
	test('the scale control is one Tab stop: arrows step it, Home and End go to the bounds', async ({ page }) => {
		await openFleet(page);
		const orders = tile(page, 'orders');
		const { value } = scale(page, 'orders');

		// After the name and Stop, the number of instances.
		await orders.locator('button.command').focus();
		await page.keyboard.press('Tab');
		await expect(value).toBeFocused();
		expect(await value.evaluate((element) => getComputedStyle(element).outlineStyle)).toBe('solid');

		await page.keyboard.press('ArrowUp');
		await expect(value).toHaveText('2');
		await expect(value).toHaveAttribute('aria-valuetext', /^2 instances/);
		await page.keyboard.press('End');
		await expect(value).toHaveText('5');
		await expect(orders.getByTestId('replicas')).toHaveText('5/5 ready');
		await page.keyboard.press('ArrowUp');
		await expect(value).toHaveText('5');
		await page.keyboard.press('Home');
		await expect(value).toHaveText('1');
		await expect(orders.getByTestId('replicas')).toHaveText('1/1 ready');
		await expect(value).toBeFocused();
	});

	test('the bounds form: fields reached with Tab, Enter sets them', async ({ page }) => {
		await page.goto('/i/orders');
		const section = sidebar(page).getByTestId('scaling');
		await section.getByTestId('scaling-min').focus();
		await page.keyboard.press('Control+A');
		await page.keyboard.type('2');
		await page.keyboard.press('Tab');
		await expect(section.getByTestId('scaling-max')).toBeFocused();
		await page.keyboard.press('ArrowDown');
		await expect(section.getByTestId('scaling-max')).toHaveValue('4');
		await page.keyboard.press('Enter');
		await expect(section.getByTestId('scaling-done')).toHaveText('Bounds set.');
		await expect(section.getByTestId('scaling-min')).toHaveValue('2');
		await expect(section.getByTestId('scaling-max')).toHaveValue('4');
		await expect(section.getByTestId('scaling-wanted')).toContainText('2 instances wanted.');
	});
});
