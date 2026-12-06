// Slice 4 against the mock: the scale control of a tile, a singleton that
// refuses a second instance, the bounds in the sidebar, rollouts that
// progress, complete or revert, the instance list, a scale proposal of the
// assistant, and the keyboard. Uses the hooks of the mock and is skipped
// against a real Factory; scaling-core.spec.ts holds what runs against one.
//
// The scalable integration is `pricing`: it receives over AS2, so its
// instances share the work (it starts with 2, at version 2). The others start
// with a timer, `orders` included: singletons, as the contract's rule says.

import { expect, test, type APIRequestContext, type Locator, type Page } from '@playwright/test';
import process from 'node:process';
import { ask, card, dock } from './assistant.ts';
import { sidebar } from './design.ts';
import { openFleet, tile } from './tiles.ts';

test.skip(Boolean(process.env.AIF_BASE_URL), 'needs the hooks of the mock');

async function hook(request: APIRequestContext, path: string, data: object = {}) {
	const response = await request.post(`/__mock/${path}`, { data });
	expect(response.ok(), `/__mock/${path}`).toBe(true);
}

async function api(request: APIRequestContext, method: 'post' | 'put', path: string, data: object = {}) {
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

/** Whether all of an element's text is on screen: nothing clipped or cut with an ellipsis. */
async function readable(locator: Locator): Promise<boolean> {
	return locator.evaluate((element) => {
		const box = element.getBoundingClientRect();
		const tileBox = element.closest('[data-testid="tile"]')?.getBoundingClientRect();
		return element.scrollWidth <= element.clientWidth + 1 && (!tileBox || box.right <= tileBox.right + 0.5);
	});
}

test.describe('the scale control', () => {
	test('scales up and down within the bounds, and the tile follows the instances', async ({ page }) => {
		await openFleet(page);
		const pricing = tile(page, 'pricing');
		const { value, less, more } = scale(page, 'pricing');
		await expect(value).toHaveText('2');
		await expect(value).toHaveAttribute('aria-valuemin', '1');
		await expect(value).toHaveAttribute('aria-valuemax', '5');
		await expect(pricing.getByTestId('scale')).toHaveAttribute('data-class', 'scalable');

		await less.click();
		await expect(value).toHaveText('1');
		await expect(pricing.getByTestId('replicas')).toHaveText('1/1 ready');
		await expect(less).toBeDisabled();

		await more.click();
		await expect(value).toHaveText('2');
		await more.click();
		await expect(value).toHaveText('3');
		await expect(pricing.getByTestId('replicas')).toHaveText('3/3 ready');
		await expect(scale(page, 'pricing').control).not.toHaveAttribute('data-pending');
		// It runs while the new instances start.
		await expect(pricing).toHaveAttribute('data-state', 'running');

		// Up to the most, and no further.
		for (const next of ['4', '5']) {
			await more.click();
			await expect(value).toHaveText(next);
		}
		await expect(more).toBeDisabled();
		await expect(pricing.getByTestId('replicas')).toHaveText('5/5 ready');
		await expect(pricing.getByTestId('scale-problem')).toHaveCount(0);
	});

	test('a singleton shows its one instance, disabled, with the reason: orders starts with a timer', async ({ page }) => {
		await openFleet(page);
		for (const [id, reason] of [
			['ticker', 'It runs one instance only: flow main, source tick (timer).'],
			['orders', 'It runs one instance only: flow intake, source tick (timer).']
		] as const) {
			const { control, value, less, more } = scale(page, id);
			await expect(value).toHaveText('1');
			await expect(value).toHaveAttribute('aria-disabled', 'true');
			await expect(less).toBeDisabled();
			await expect(more).toBeDisabled();
			await expect(control).toContainText('singleton');
			await expect(control).toHaveAttribute('title', reason);
			await expect(value).toHaveAccessibleDescription(reason);
		}

		// Pressed anyway, nothing is asked.
		let asked = false;
		await page.route('**/api/integrations/ticker/scale', (route) => {
			asked = true;
			return route.continue();
		});
		const { value } = scale(page, 'ticker');
		await value.focus();
		await page.keyboard.press('ArrowUp');
		await expect(value).toHaveText('1');
		expect(asked).toBe(false);
	});

	test('names only the number: one accessible name for the control', async ({ page }) => {
		await openFleet(page);
		await expect(page.getByRole('spinbutton', { name: 'Instances of Pricing feed' })).toHaveCount(1);
		await expect(page.getByRole('group', { name: 'Instances of Pricing feed' })).toHaveCount(0);
	});

	test('a refusal says its detail at the control: 409 singleton, 400 out-of-bounds; dismissed, the focus is on the number', async ({ page, request }) => {
		await openFleet(page);
		const pricing = tile(page, 'pricing');

		await hook(request, 'fail-next', {
			route: 'scale',
			status: 409,
			title: 'Conflict',
			code: 'singleton',
			field: 'replicas',
			detail: 'Pricing feed runs one instance only: flow main, source receive (timer).'
		});
		await scale(page, 'pricing').more.click();
		const problem = pricing.getByTestId('scale-problem');
		await expect(problem).toHaveAttribute('role', 'alert');
		await expect(problem).toHaveAttribute('data-code', 'singleton');
		await expect(problem).toContainText('Scale did not work: Conflict');
		await expect(problem).toContainText('runs one instance only: flow main, source receive (timer).');
		// The number goes back to what the Factory says.
		await expect(scale(page, 'pricing').value).toHaveText('2');

		await hook(request, 'fail-next', {
			route: 'scale',
			status: 400,
			title: 'Bad Request',
			code: 'out-of-bounds',
			field: 'replicas',
			detail: '3 is outside the bounds of Pricing feed: 1 to 2.'
		});
		await scale(page, 'pricing').more.click();
		await expect(problem).toHaveAttribute('data-code', 'out-of-bounds');
		await expect(problem).toContainText('3 is outside the bounds of Pricing feed: 1 to 2.');

		await pricing.getByRole('button', { name: 'Dismiss the scale problem of Pricing feed' }).click();
		await expect(problem).toHaveCount(0);
		await expect(scale(page, 'pricing').value).toBeFocused();
		await page.keyboard.press('ArrowUp');
		await expect(pricing.getByTestId('replicas')).toHaveText('3/3 ready');
	});

	test('keeps the number across Stop and Play, and a fresh page scales a stopped integration', async ({ page, request }) => {
		await openFleet(page);
		const pricing = tile(page, 'pricing');

		await pricing.locator('button.command').click();
		await expect(pricing).toHaveAttribute('data-state', 'stopped');
		await expect(pricing.getByTestId('replicas')).toHaveText('0/0 ready');
		await expect(scale(page, 'pricing').value).toHaveText('2');

		// Another page, opened while it is stopped, knows the number and changes it.
		const other = await page.context().newPage();
		await openFleet(other);
		const { value, more } = scale(other, 'pricing');
		await expect(value).toHaveText('2');
		await more.click();
		await expect(value).toHaveText('3');
		await expect(scale(other, 'pricing').control).not.toHaveAttribute('data-pending');
		// And the first page agrees.
		await expect(scale(page, 'pricing').value).toHaveText('3');
		await other.close();

		await pricing.locator('button.command').click();
		await expect(pricing).toHaveAttribute('data-state', 'running');
		await expect(pricing.getByTestId('replicas')).toHaveText('3/3 ready');
		expect((await (await request.get('/api/integrations/pricing')).json()).replicas).toEqual({ desired: 3, ready: 3, wanted: 3 });
	});
});

test.describe('a Factory of slice 3', () => {
	test('sends no scaling: no control, no rollout, no Scaling section, no error', async ({ page, request }) => {
		const errors: string[] = [];
		page.on('pageerror', (error) => errors.push(error.message));
		const strip = ({ scaling: _scaling, rollout: _rollout, replicas, ...rest }: Record<string, unknown>) => {
			const { wanted: _wanted, ...older } = replicas as Record<string, number>;
			return { ...rest, replicas: older };
		};
		const { integrations } = (await (await request.get('/api/integrations')).json()) as { integrations: Record<string, unknown>[] };
		// A stream of one snapshot without scaling; the page reconnects to the same.
		await page.route('**/api/events', (route) =>
			route.fulfill({
				status: 200,
				headers: { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store' },
				body: `event: fleet.snapshot\ndata: ${JSON.stringify({ at: new Date().toISOString(), integrations: integrations.map(strip) })}\n\n`
			})
		);
		await page.route('**/api/integrations/pricing', async (route) => {
			await route.fulfill({ json: strip((await (await route.fetch()).json()) as Record<string, unknown>) });
		});

		await page.goto('/');
		await expect(tile(page, 'pricing')).toBeVisible();
		await expect(page.getByTestId('scale')).toHaveCount(0);
		await expect(tile(page, 'pricing').getByTestId('replicas')).toHaveText('2/2 ready');
		await expect(page.getByTestId('rollout-progress')).toHaveCount(0);

		await page.goto('/i/pricing');
		await expect(page.getByTestId('source-editor')).toBeVisible();
		await expect(sidebar(page).getByTestId('scaling')).toHaveCount(0);
		expect(errors).toEqual([]);
	});
});

test.describe('the bounds in the sidebar', () => {
	test('set, the fields show the new bounds at once, the focus stays, and the tile follows', async ({ page, request }) => {
		await api(request, 'post', 'pricing/scale', { replicas: 4 });
		await page.goto('/i/pricing');
		const section = sidebar(page).getByTestId('scaling');
		await expect(section.getByTestId('scaling-class')).toContainText('Scalable');
		await expect(section.getByTestId('scaling-min')).toHaveValue('1');
		await expect(section.getByTestId('scaling-max')).toHaveValue('5');
		await expect(section.getByTestId('scaling-save')).toHaveAttribute('aria-disabled', 'true');

		// Every value the field takes from now on: never the old bounds again after Set.
		const max = section.getByTestId('scaling-max');
		await max.fill('2');
		await max.evaluate((element: HTMLInputElement) => {
			const seen: string[] = [];
			(element as HTMLInputElement & { __seen?: string[] }).__seen = seen;
			const watch = () => seen.push(element.value);
			setInterval(watch, 20);
		});
		const save = section.getByTestId('scaling-save');
		await save.click();
		await expect(section.getByTestId('scaling-done')).toHaveText('Bounds set.');
		await expect(save).toBeFocused();
		await expect(save).toHaveAttribute('aria-disabled', 'true');
		await expect(max).toHaveValue('2');
		await expect(section.getByTestId('scaling-wanted')).toContainText('2 instances wanted.');
		await page.waitForTimeout(1500);
		expect(await max.evaluate((element) => (element as HTMLInputElement & { __seen?: string[] }).__seen ?? [])).not.toContain('5');

		await page.getByRole('link', { name: 'Factory' }).click();
		const { value, more } = scale(page, 'pricing');
		await expect(value).toHaveText('2');
		await expect(value).toHaveAttribute('aria-valuemax', '2');
		await expect(more).toBeDisabled();
		await expect(tile(page, 'pricing').getByTestId('replicas')).toHaveText('2/2 ready');
	});

	test('what is wrong is said at the field, as typed and as refused: a singleton refuses a second instance', async ({ page }) => {
		await page.goto('/i/pricing');
		const section = sidebar(page).getByTestId('scaling');
		await section.getByTestId('scaling-min').fill('4');
		await section.getByTestId('scaling-max').fill('2');
		await section.getByTestId('scaling-save').click();
		const typed = section.getByTestId('scaling-max-error');
		await expect(typed).toHaveText('The most is at least the least (4).');
		await expect(typed).not.toHaveAttribute('role', 'alert');
		await expect(section.getByTestId('scaling-max')).toHaveAttribute('aria-invalid', 'true');
		await expect(section.getByTestId('scaling-max')).toBeFocused();
		await expect(section.getByTestId('scaling-max')).toHaveAccessibleDescription('The most is at least the least (4).');

		await page.goto('/i/orders');
		const orders = sidebar(page).getByTestId('scaling');
		await expect(orders.getByTestId('scaling-class')).toContainText('Singleton');
		await expect(orders.getByTestId('scaling-reason')).toHaveText('It runs one instance only: flow intake, source tick (timer).');
		await orders.getByTestId('scaling-max').fill('3');
		await orders.getByTestId('scaling-save').click();
		const refused = orders.getByTestId('scaling-max-error');
		await expect(refused).toHaveAttribute('role', 'alert');
		await expect(refused).toContainText('The integration is a singleton');
		await expect(refused).toContainText('Orders intake runs one instance only: flow intake, source tick (timer).');
		await expect(orders.getByTestId('scaling-max')).toBeFocused();
		await expect(orders.getByTestId('scaling-max')).toHaveValue('3');
	});

	test('a refusal naming the least goes to the least', async ({ page, request }) => {
		await page.goto('/i/pricing');
		const section = sidebar(page).getByTestId('scaling');
		await hook(request, 'fail-next', { route: 'scaling', status: 400, title: 'Bad Request', field: 'minReplicas', detail: 'minReplicas is too high.' });
		await section.getByTestId('scaling-min').fill('3');
		await section.getByTestId('scaling-save').click();
		await expect(section.getByTestId('scaling-min-error')).toHaveText('Bad Request: minReplicas is too high.');
		await expect(section.getByTestId('scaling-min')).toBeFocused();
		await expect(section.getByTestId('scaling-max-error')).toHaveCount(0);
	});
});

test.describe('rollouts', () => {
	test('a deploy progresses one instance at a time on the tile, and completes; the sidebar shows it ended', async ({ page, request }) => {
		test.setTimeout(60_000);
		await api(request, 'post', 'pricing/scale', { replicas: 3 });
		await hook(request, 'integrations/pricing/version', { message: 'longer timeout' });
		await openFleet(page);
		const pricing = tile(page, 'pricing');
		await expect(pricing.getByTestId('replicas')).toHaveText('3/3 ready');

		await api(request, 'post', 'pricing/deploy', { version: 3 });
		const progress = pricing.getByTestId('rollout-progress');
		await expect(progress).toContainText('v2 → v3, 0 of 3');
		expect(await readable(progress)).toBe(true);
		await expect(progress).toContainText('v2 → v3, 1 of 3', { timeout: 15_000 });
		await expect(progress).toContainText('v2 → v3, 2 of 3', { timeout: 15_000 });
		expect(await readable(progress)).toBe(true);
		// Never fewer ready than wanted while it rolls.
		await expect(pricing.getByTestId('replicas')).toHaveText('3/3 ready');
		await expect(progress).toHaveCount(0, { timeout: 20_000 });
		await expect(pricing.getByTestId('deployed-version')).toHaveText('v3');
		await expect(pricing.getByTestId('rollout-reason')).toHaveCount(0);

		await pricing.getByRole('link', { name: 'Pricing feed' }).click();
		await page.getByTestId('tab-version').click();
		const rollout = sidebar(page).getByTestId('rollout');
		await expect(rollout).toHaveAttribute('data-phase', 'complete');
		await expect(rollout.getByTestId('rollout-phase')).toHaveText('Complete');
		await expect(rollout.getByTestId('rollout-versions')).toContainText('v2');
		await expect(rollout.getByTestId('rollout-versions')).toContainText('v3');
		await expect(rollout.getByTestId('rollout-ended')).not.toBeEmpty();
		await expect(rollout).not.toContainText('Seen');
	});

	test('the progress of a singleton reads whole on its tile', async ({ page, request }) => {
		await hook(request, 'integrations/ticker/version', {});
		await openFleet(page);
		const ticker = tile(page, 'ticker');
		await api(request, 'post', 'ticker/deploy', { version: 2 });
		const progress = ticker.getByTestId('rollout-progress');
		await expect(progress).toContainText('v1 → v2, 0 of 1');
		expect(await readable(progress)).toBe(true);
		await expect(progress).toHaveCount(0, { timeout: 15_000 });
	});

	test('a deploy that reverts says why on the tile and in the sidebar, as text, until the next deploy', async ({ page, request }) => {
		const reason = 'v3 was not ready within 2m: runtime exited with status 1: <b>boom</b>';
		await hook(request, 'integrations/pricing/version', {});
		await hook(request, 'integrations/pricing/revert-next', { reason, afterMs: 2500 });
		await openFleet(page);
		const pricing = tile(page, 'pricing');

		await api(request, 'post', 'pricing/deploy', { version: 3 });
		await expect(pricing.getByTestId('rollout-progress')).toContainText('v2 → v3');
		const shown = pricing.getByTestId('rollout-reason');
		await expect(shown).toHaveText(`v3 was reverted, back to v2: ${reason}`);
		await expect(shown.locator('*')).toHaveCount(0);
		await expect(pricing.getByTestId('deployed-version')).toHaveText('v2');
		await expect(pricing.getByTestId('saved-mark')).toHaveText('v3 saved');

		await pricing.getByRole('link', { name: 'Pricing feed' }).click();
		await page.getByTestId('tab-version').click();
		const rollout = sidebar(page).getByTestId('rollout');
		await expect(rollout).toHaveAttribute('data-phase', 'reverted');
		await expect(rollout.getByTestId('rollout-phase')).toHaveText('Reverted');
		await expect(rollout.getByTestId('rollout-why')).toHaveText(reason);
		await expect(rollout.getByTestId('rollout-ended')).not.toBeEmpty();

		// The next deploy ends it.
		await api(request, 'post', 'pricing/deploy', { version: 3 });
		await expect(rollout).toHaveAttribute('data-phase', /progressing|complete/);
		await page.getByRole('link', { name: 'Factory' }).click();
		await expect(tile(page, 'pricing').getByTestId('rollout-reason')).toHaveCount(0);
	});

	test('the instance list shows the versions of both during a rollout', async ({ page, request }) => {
		await hook(request, 'integrations/pricing/version', {});
		await page.goto('/i/pricing?tab=instances');
		const list = sidebar(page).getByTestId('instance');
		await expect(list).toHaveCount(2);
		await expect(list.getByTestId('instance-version')).toHaveText(['v2', 'v2']);
		await expect(list.first().getByTestId('instance-node')).not.toHaveText('–');
		await expect(list.first().getByTestId('instance-restarts')).toHaveText('0');
		await expect(list.first().getByTestId('instance-state')).toHaveText('Ready');

		await api(request, 'post', 'pricing/deploy', { version: 3 });
		await expect(sidebar(page).getByTestId('instances-rollout')).toContainText('Rolling out from version 2 to version 3');
		const fresh = sidebar(page).locator('[data-testid="instance"][data-version="3"]');
		await expect(fresh.first()).toBeVisible();
		await expect(fresh.first()).toHaveAttribute('data-new', '');
		await expect(fresh.first()).toContainText('new');
		await expect(sidebar(page).locator('[data-testid="instance"][data-version="2"]').first()).toBeVisible();
		// Newest version first.
		await expect(list.first()).toHaveAttribute('data-version', '3');

		await expect(list.getByTestId('instance-version')).toHaveText(['v3', 'v3'], { timeout: 20_000 });
		await expect(sidebar(page).getByTestId('instances-rollout')).toHaveCount(0);
	});
});

test.describe('the assistant', () => {
	test('"scale pricing to 3": the card with the replicas and the scaling; approved, the instances grow', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'scale pricing to 3');

		const proposal = card(dock(page));
		await expect(proposal).toHaveAttribute('data-status', 'pending');
		await expect(proposal.getByTestId('card-title')).toHaveText('Scale Pricing feed to 3 (from 2)');
		await expect(proposal.getByTestId('card-state')).toContainText('Running');
		await expect(proposal.getByTestId('card-state')).toContainText('2 of 2 ready');
		await expect(proposal.getByTestId('card-state')).toContainText('2 instances wanted');
		await expect(proposal.getByTestId('card-replicas')).toHaveText(/2\s*→\s*to\s*3/);
		await expect(proposal.getByTestId('card-scaling')).toContainText('Scalable, 1 to 5');
		await expect(proposal.getByTestId('card-singleton')).toHaveCount(0);
		// Nothing of a deploy: no validation, no capabilities.
		await expect(proposal.getByTestId('card-validation')).toHaveCount(0);
		await expect(proposal.getByTestId('card-capabilities')).toHaveCount(0);

		await proposal.getByTestId('approve').click();
		await expect(proposal).toHaveAttribute('data-status', 'executed');
		await expect(proposal.getByTestId('card-outcome')).toContainText('Pricing feed runs 3 instances now.');
		await expect(tile(page, 'pricing').getByTestId('replicas')).toHaveText('3/3 ready');
		await expect(scale(page, 'pricing').value).toHaveText('3');
	});

	test('the card of a stopped integration says how many it wants, not "0 of 0 ready"', async ({ page, request }) => {
		await api(request, 'post', 'pricing/stop');
		await openFleet(page);
		await expect(tile(page, 'pricing')).toHaveAttribute('data-state', 'stopped');
		await ask(page, 'scale pricing to 4');

		const state = card(dock(page)).getByTestId('card-state');
		await expect(state).toContainText('Stopped');
		await expect(state).toContainText('2 instances wanted');
		await expect(state).not.toContainText('0 of 0');
	});

	test('"scale orders to 3": orders is a singleton, so no proposal, and the assistant says why', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'scale orders to 3');
		await expect(card(dock(page))).toHaveCount(0);
		const answer = dock(page).locator('[data-role="assistant"]').last();
		await expect(answer).toContainText('is a singleton');
		await expect(answer).toContainText('flow intake, source tick (timer)');
	});
});

test.describe('the keyboard', () => {
	test('the scale control is one Tab stop: arrows step it, Home and End go to the bounds', async ({ page }) => {
		await openFleet(page);
		const pricing = tile(page, 'pricing');
		const { value } = scale(page, 'pricing');

		// After the name and Stop, the number of instances.
		await pricing.locator('button.command').focus();
		await page.keyboard.press('Tab');
		await expect(value).toBeFocused();
		expect(await value.evaluate((element) => getComputedStyle(element).outlineStyle)).toBe('solid');

		await page.keyboard.press('ArrowUp');
		await expect(value).toHaveText('3');
		await expect(value).toHaveAttribute('aria-valuetext', /^3 instances/);
		await page.keyboard.press('End');
		await expect(value).toHaveText('5');
		await expect(pricing.getByTestId('replicas')).toHaveText('5/5 ready');
		await page.keyboard.press('ArrowUp');
		await expect(value).toHaveText('5');
		await page.keyboard.press('Home');
		await expect(value).toHaveText('1');
		await expect(pricing.getByTestId('replicas')).toHaveText('1/1 ready');
		await expect(value).toBeFocused();
	});

	test('the bounds form: fields reached with Tab, Enter sets them, the focus stays', async ({ page }) => {
		await page.goto('/i/pricing');
		const section = sidebar(page).getByTestId('scaling');
		await section.getByTestId('scaling-min').focus();
		await page.keyboard.press('Control+A');
		await page.keyboard.type('3');
		await page.keyboard.press('Tab');
		await expect(section.getByTestId('scaling-max')).toBeFocused();
		await page.keyboard.press('ArrowDown');
		await expect(section.getByTestId('scaling-max')).toHaveValue('4');
		await page.keyboard.press('Enter');
		await expect(section.getByTestId('scaling-done')).toHaveText('Bounds set.');
		await expect(section.getByTestId('scaling-max')).toBeFocused();
		await expect(section.getByTestId('scaling-min')).toHaveValue('3');
		await expect(section.getByTestId('scaling-max')).toHaveValue('4');
		await expect(section.getByTestId('scaling-wanted')).toContainText('3 instances wanted.');
	});
});
