// What needs a forced situation: a failing call, a runtime that died, a
// stream that drops. These use the hooks of the mock (/__mock) and are skipped
// against a real Factory.

import { expect, test, type APIRequestContext, type Locator, type Page } from '@playwright/test';
import process from 'node:process';
import { command, count, openFleet, tile } from './tiles.ts';

test.skip(Boolean(process.env.AIF_BASE_URL), 'needs the hooks of the mock');

async function hook(request: APIRequestContext, method: 'post' | 'put' | 'delete', path: string, data?: object) {
	const response = await request[method](`/__mock/${path}`, { data });
	expect(response.ok(), `${method} /__mock/${path}`).toBe(true);
}

test.beforeEach(async ({ request }) => {
	await hook(request, 'post', 'reset');
});

/**
 * Records every value an attribute of an element takes from now on. A pending
 * button can settle within milliseconds; this sees it however short it was.
 */
async function recordAttribute(locator: Locator, attribute: string): Promise<() => Promise<(string | null)[]>> {
	await locator.evaluate((element, name) => {
		const seen: (string | null)[] = [];
		(element as HTMLElement & { __seen?: (string | null)[] }).__seen = seen;
		new MutationObserver(() => seen.push(element.getAttribute(name))).observe(element, {
			attributes: true,
			attributeFilter: [name]
		});
	}, attribute);
	return () =>
		locator.evaluate((element) => (element as HTMLElement & { __seen?: (string | null)[] }).__seen ?? []);
}

test.describe('the grid', () => {
	test('shows every integration, sorted by name, each with its state in a word', async ({ page }) => {
		await openFleet(page);

		const tiles = page.getByTestId('tile');
		await expect(tiles).toHaveCount(6);
		await expect(tiles.locator('h2')).toHaveText([
			'EDI inbound',
			'Invoice export',
			'Ledger sync',
			'Orders intake',
			'Pricing feed',
			'Ticker'
		]);
		await expect(tiles.locator('.badge')).toHaveText([
			'Failed',
			'Stopped',
			'Degraded',
			'Running',
			'Running',
			'Running'
		]);
		// A shape beside every word: the state is never colour alone.
		await expect(tiles.locator('.badge svg')).toHaveCount(6);
		await expect(page.getByTestId('shown')).toHaveText('6 integrations');
	});

	test('spins only for a tile that is starting, never for the filter chip', async ({ page, request }) => {
		await openFleet(page);
		const running = (locator: Locator) =>
			locator.evaluate((element) => element.getAnimations({ subtree: true }).filter((a) => a.playState === 'running').length);
		const chip = page.locator('[data-state-filter="starting"]');
		await expect(chip).toBeVisible();
		expect(await running(chip)).toBe(0);

		await hook(request, 'post', 'integrations/invoices/state', { state: 'starting' });
		const badge = tile(page, 'invoices').locator('.badge');
		await expect(badge).toHaveText('Starting');
		expect(await running(badge)).toBeGreaterThan(0);
		expect(await running(chip)).toBe(0);
	});

	test('offers Play or Stop by the desired state', async ({ page }) => {
		await openFleet(page);

		await expect(command(tile(page, 'invoices'))).toHaveText('Play');
		await expect(command(tile(page, 'ticker'))).toHaveText('Stop');
		// Failed, but wanted running: the way out is Stop.
		await expect(command(tile(page, 'edi-inbound'))).toHaveText('Stop');
		await expect(page.getByRole('button', { name: 'Play Invoice export' })).toBeVisible();
	});

	test('shows counts compact above 10,000, with the exact number at hand', async ({ page }) => {
		await openFleet(page);

		// Stopped: its counts stand still, so the texts are known.
		const invoices = tile(page, 'invoices');
		const processed = invoices.locator('[data-count="processed"]');
		await expect(processed.locator('[aria-hidden="true"]')).toHaveText('48.2K');
		await expect(processed).toHaveAttribute('title', '48,210');
		await expect(processed.locator('.sr-only')).toHaveText('48,210');
		await expect(invoices.locator('[data-count="failed"]')).toHaveText('127');
		await expect(invoices.locator('[data-count="failed"]')).not.toHaveAttribute('title');

		expect(
			await processed.evaluate((element) => getComputedStyle(element).fontVariantNumeric)
		).toContain('tabular-nums');
	});

	test('shows the deployed version and ready over desired replicas', async ({ page }) => {
		await openFleet(page);

		await expect(tile(page, 'ledger-sync').locator('.foot')).toContainText('v12');
		await expect(tile(page, 'orders').getByTestId('replicas')).toHaveText('1/1 ready');
		await expect(tile(page, 'edi-inbound').getByTestId('replicas')).toHaveText('0/1 ready');
		await expect(tile(page, 'invoices').getByTestId('replicas')).toHaveText('0/0 ready');
	});

	test('draws a sparkline from /stats when a tile appears', async ({ page }) => {
		const asked = page.waitForRequest((request) => request.url().includes('/api/integrations/orders/stats'));
		await openFleet(page);
		expect(new URL((await asked).url()).searchParams.get('minutes')).toBe('60');

		const chart = tile(page, 'orders').getByRole('img');
		await expect(chart).toHaveAccessibleName(/Orders intake: processed per minute over the last hour, latest [\d,]+, peak [\d,]+/);
		await expect(chart.locator('path.line')).toHaveAttribute('d', /^M[\d.]+,[\d.]+( L[\d.]+,[\d.]+){50,}$/);
	});

	test('fetches the stats of tiles on screen and just below the fold, not further', async ({ page, request }) => {
		// Six rows of three: most of them below the fold of a low window.
		for (let n = 1; n <= 12; n++) {
			const id = `zz-${String(n).padStart(2, '0')}`;
			await hook(request, 'put', `integrations/${id}`, { name: `Zz ${id}`, state: 'stopped' });
		}
		const asked = new Set<string>();
		page.on('request', (r) => {
			const match = /\/api\/integrations\/([^/]+)\/stats/.exec(r.url());
			if (match) asked.add(match[1]!);
		});
		await page.setViewportSize({ width: 1440, height: 600 });
		await openFleet(page);
		await expect(page.getByTestId('tile')).toHaveCount(18);
		await expect.poll(() => asked.size).toBeGreaterThan(0);
		await page.waitForTimeout(500);

		// How far below the bottom of the scroller each tile starts.
		const below = await page.evaluate(() => {
			const scroller = document.querySelector('[data-tile-scroller]')!.getBoundingClientRect();
			return [...document.querySelectorAll<HTMLElement>('[data-testid="grid"] > li')].map((cell) => ({
				id: cell.dataset.id!,
				below: cell.getBoundingClientRect().top - scroller.bottom
			}));
		});
		const nearby = below.filter((cell) => cell.below < 200).map((cell) => cell.id);
		const far = below.filter((cell) => cell.below > 280).map((cell) => cell.id);
		// The test means something only when both kinds exist, and some of
		// the nearby tiles are below the fold.
		expect(below.some((cell) => cell.below > 0 && cell.below < 200)).toBe(true);
		expect(far.length).toBeGreaterThan(0);

		expect(nearby.filter((id) => !asked.has(id))).toEqual([]);
		expect(far.filter((id) => asked.has(id))).toEqual([]);
	});

	test('adds a tile for a new integration and drops the tile of one that is gone', async ({ page, request }) => {
		await openFleet(page);

		await hook(request, 'put', 'integrations/audit-log', { name: 'Audit log', state: 'stopped' });
		await expect(tile(page, 'audit-log')).toBeVisible();
		await expect(page.getByTestId('tile').locator('h2').first()).toHaveText('Audit log');

		await hook(request, 'delete', 'integrations/audit-log');
		await expect(tile(page, 'audit-log')).toHaveCount(0);
		await expect(page.getByTestId('tile')).toHaveCount(6);
	});
});

test.describe('live counts', () => {
	test('count up without a reload, and a change is marked briefly', async ({ page }) => {
		await openFleet(page);
		const ticker = tile(page, 'ticker');
		const processed = ticker.locator('[data-count="processed"]');

		const first = await count(ticker, 'processed');
		await expect.poll(() => count(ticker, 'processed')).toBeGreaterThan(first);
		await expect(processed).toHaveText(new RegExp(`^\\s*1,\\d{3}\\s*$`));

		await expect(processed).toHaveClass(/mark-[ab]/);
		expect(await processed.evaluate((element) => getComputedStyle(element).animationName)).not.toBe('none');
		// What does not change is not marked.
		await expect(tile(page, 'invoices').locator('[data-count="processed"]')).not.toHaveClass(/mark-/);
	});

	test('a busy tile is calm: In flight is never marked, Processed at most once in five seconds', async ({ page }) => {
		await openFleet(page);
		const orders = tile(page, 'orders');
		// Orders changes four times a second: every change of In flight and Processed.
		const inFlight = await recordAttribute(orders.locator('[data-count="inFlight"]'), 'class');
		const processed = await recordAttribute(orders.locator('[data-count="processed"]'), 'class');
		const failedBefore = await count(orders, 'failed');

		// On purpose a plain wait: what is measured is how often it glows in it.
		await page.waitForTimeout(6000);

		expect((await inFlight()).filter((value) => /mark-/.test(value ?? ''))).toEqual([]);
		const marks = (await processed()).filter((value) => /mark-/.test(value ?? '')).length;
		expect(marks).toBeGreaterThanOrEqual(1);
		expect(marks).toBeLessThanOrEqual(2);
		// Orders fails now and then: a new failure is marked.
		await expect.poll(() => count(orders, 'failed'), { timeout: 20_000 }).toBeGreaterThan(failedBefore);
		await expect(orders.locator('[data-count="failed"]')).toHaveClass(/mark-[ab]/);
	});

	test('nothing animates under prefers-reduced-motion', async ({ page }) => {
		await page.emulateMedia({ reducedMotion: 'reduce' });
		await openFleet(page);
		const ticker = tile(page, 'ticker');
		const processed = ticker.locator('[data-count="processed"]');

		const first = await count(ticker, 'processed');
		await expect.poll(() => count(ticker, 'processed')).toBeGreaterThan(first);
		await expect(processed).toHaveClass(/mark-[ab]/);

		const moving = await page.evaluate(() =>
			document.getAnimations().filter((animation) => animation.playState === 'running').length
		);
		expect(moving).toBe(0);
		expect(await processed.evaluate((element) => getComputedStyle(element).animationName)).toBe('none');
	});
});

test.describe('Play and Stop', () => {
	test('Stop goes pending at once and settles when the stream confirms', async ({ page }) => {
		await openFleet(page);
		const ticker = tile(page, 'ticker');
		const button = command(ticker);
		const busy = await recordAttribute(button, 'aria-busy');
		const states = await recordAttribute(ticker, 'data-state');

		await button.click();

		await expect(ticker).toHaveAttribute('data-state', 'stopped');
		await expect(button).toHaveText('Play');
		await expect(button).not.toHaveAttribute('aria-busy');
		await expect(ticker.getByTestId('replicas')).toHaveText('0/0 ready');
		// It was pending, and it is not any more.
		expect(await busy()).toEqual(['true', null]);
		expect(await states()).toEqual(['stopping', 'stopped']);
		await expect(ticker.getByTestId('problem')).toHaveCount(0);
	});

	test('Play goes pending at once, then starting, then running', async ({ page }) => {
		await openFleet(page);
		const invoices = tile(page, 'invoices');
		const button = command(invoices);
		const before = await count(invoices, 'processed');
		const busy = await recordAttribute(button, 'aria-busy');
		const states = await recordAttribute(invoices, 'data-state');

		await button.click();

		await expect(invoices).toHaveAttribute('data-state', 'running');
		await expect(button).toHaveText('Stop');
		expect(await busy()).toEqual(['true', null]);
		expect(await states()).toEqual(['starting', 'running']);
		await expect.poll(() => count(invoices, 'processed')).toBeGreaterThan(before);
	});

	test('a pending button is marked busy and ignores a second click', async ({ page }) => {
		// Hold the answer of the call and every event after the snapshot: the
		// button stays pending for as long as the test wants to look at it.
		let release!: () => void;
		const held = new Promise<void>((resolve) => (release = resolve));
		let calls = 0;
		await page.route('**/api/integrations/ticker/stop', async (route) => {
			calls += 1;
			await held;
			await route.continue();
		});
		await openFleet(page);
		const button = command(tile(page, 'ticker'));

		await button.click();
		await expect(button).toHaveAttribute('aria-busy', 'true');
		await expect(button).toHaveAttribute('aria-disabled', 'true');
		await expect(button).toHaveAttribute('data-pending', '');
		await button.click({ force: true });
		expect(calls).toBe(1);

		release();
		await expect(tile(page, 'ticker')).toHaveAttribute('data-state', 'stopped');
		await expect(button).not.toHaveAttribute('aria-busy');
	});

	test('a failed call puts the button back and shows the title and detail of the problem', async ({ page, request }) => {
		await openFleet(page);
		const ticker = tile(page, 'ticker');
		const button = command(ticker);
		await hook(request, 'post', 'fail-next', {
			status: 503,
			title: 'The runtime could not be stopped',
			detail: 'dif did not answer within 5 seconds.'
		});

		await button.click();

		const problem = ticker.getByRole('alert');
		await expect(problem).toContainText('Stop did not work: The runtime could not be stopped');
		await expect(problem).toContainText('dif did not answer within 5 seconds.');
		await expect(button).toHaveText('Stop');
		await expect(button).not.toHaveAttribute('aria-busy');
		await expect(ticker).toHaveAttribute('data-state', 'running');

		// It can be put away, and the next try works.
		await ticker.getByRole('button', { name: 'Dismiss the problem of Ticker' }).click();
		await expect(problem).toHaveCount(0);
		await button.click();
		await expect(ticker).toHaveAttribute('data-state', 'stopped');
		await expect(ticker.getByRole('alert')).toHaveCount(0);
	});

	test('a call that never reaches the Factory shows a problem too', async ({ page }) => {
		await page.route('**/api/integrations/ticker/stop', (route) => route.abort('connectionrefused'));
		await openFleet(page);
		const ticker = tile(page, 'ticker');

		await command(ticker).click();

		await expect(ticker.getByRole('alert')).toContainText('Stop did not work: The Factory cannot be reached');
		await expect(command(ticker)).toHaveText('Stop');
	});
});

test.describe('a runtime that died', () => {
	const reason = 'runtime exited with status 1: <b>boom</b> <img src=x onerror="document.title=\'pwned\'"> & more';

	test('shows failed with its reason, as text and never as markup', async ({ page, request }) => {
		await openFleet(page);
		const ticker = tile(page, 'ticker');
		await expect(ticker.getByTestId('reason')).toHaveCount(0);

		await hook(request, 'post', 'integrations/ticker/state', { state: 'failed', reason });

		await expect(ticker).toHaveAttribute('data-state', 'failed');
		await expect(ticker.locator('.badge')).toHaveText('Failed');
		const shown = ticker.getByTestId('reason');
		await expect(shown).toHaveText(reason);
		// The angle brackets are on the screen; no element was made of them.
		expect(await shown.evaluate((element) => element.textContent)).toBe(reason);
		await expect(shown.locator('*')).toHaveCount(0);
		await expect(page).not.toHaveTitle(/pwned/);
		await expect(ticker.getByTestId('replicas')).toHaveText('0/1 ready');
		await expect(page).toHaveTitle('(3) AIF Factory');

		// It stops counting, and the reason goes when it runs again.
		const frozen = await count(ticker, 'processed');
		await hook(request, 'post', 'integrations/ticker/state', { state: 'running' });
		await expect(ticker).toHaveAttribute('data-state', 'running');
		await expect(ticker.getByTestId('reason')).toHaveCount(0);
		await expect.poll(() => count(ticker, 'processed')).toBeGreaterThan(frozen);
	});

	test('shows degraded with its reason', async ({ page }) => {
		await openFleet(page);
		const ledger = tile(page, 'ledger-sync');

		await expect(ledger.locator('.badge')).toHaveText('Degraded');
		await expect(ledger.getByTestId('reason')).toHaveText(
			'flow poll-ledger: source failed: dial tcp 10.0.4.17:5432: connect: connection refused'
		);
	});
});

test.describe('a Factory that cannot be reached', () => {
	test('says it shows the last known state and since when, and recovers by itself', async ({ page, request }) => {
		await openFleet(page);
		const banner = page.getByTestId('banner');
		const ticker = tile(page, 'ticker');
		await expect(banner).toHaveCount(0);
		const known = await count(ticker, 'processed');

		// The stream drops, and the Factory refuses a new one.
		const refused = page.waitForResponse(
			(response) => response.url().endsWith('/api/events') && response.status() === 503
		);
		await hook(request, 'post', 'stream', { up: false });

		await expect(banner).toBeVisible();
		await expect(banner).toContainText('The Factory cannot be reached.');
		await expect(banner).toContainText(/This is the last known state, from \d\d:\d\d:\d\d/);
		await expect(banner).toContainText('reconnects by itself');
		await expect(page.getByTestId('connection')).toHaveText('Reconnecting');

		// The tiles stay, visibly stale, with what was last known.
		await expect(page.getByTestId('tile')).toHaveCount(6);
		await expect(ticker).toHaveClass(/stale/);
		await expect(ticker.locator('.last-known')).toHaveText('last known');
		expect(await ticker.evaluate((element) => getComputedStyle(element).borderTopStyle)).toBe('dashed');
		expect(await count(ticker, 'processed')).toBeGreaterThanOrEqual(known);

		// The browser's own retry is refused: from here the page retries itself.
		await refused;
		await expect(banner).toBeVisible();
		const last = await count(ticker, 'processed');

		await hook(request, 'post', 'stream', { up: true });

		await expect(banner).toHaveCount(0, { timeout: 20_000 });
		await expect(page.getByTestId('connection')).toHaveText('Live');
		await expect(ticker).not.toHaveClass(/stale/);
		await expect(ticker.locator('.last-known')).toHaveCount(0);
		// The new snapshot is the truth: the ticker went on while the page could not see it.
		await expect.poll(() => count(ticker, 'processed')).toBeGreaterThan(last);
	});

	test('replaces what it had with the snapshot after the reconnect', async ({ page, request }) => {
		await openFleet(page);
		await hook(request, 'post', 'stream', { up: false });
		await expect(page.getByTestId('banner')).toBeVisible();

		// Nothing is replayed: these happen while the page cannot hear.
		await hook(request, 'delete', 'integrations/pricing');
		await hook(request, 'put', 'integrations/audit-log', { name: 'Audit log', state: 'stopped' });
		await expect(tile(page, 'pricing')).toBeVisible();

		await hook(request, 'post', 'stream', { up: true });

		await expect(page.getByTestId('banner')).toHaveCount(0, { timeout: 20_000 });
		await expect(tile(page, 'pricing')).toHaveCount(0);
		await expect(tile(page, 'audit-log')).toBeVisible();
	});

	test('says so when it was never reached', async ({ page, request }) => {
		await hook(request, 'post', 'stream', { up: false });
		await page.goto('/');

		await expect(page.getByTestId('banner')).toContainText('The Factory cannot be reached.');
		await expect(page.getByTestId('banner')).toContainText('Nothing to show yet.');
		await expect(page.getByTestId('tile')).toHaveCount(0);

		await hook(request, 'post', 'stream', { up: true });
		await expect(page.getByTestId('tile')).toHaveCount(6, { timeout: 20_000 });
		await expect(page.getByTestId('banner')).toHaveCount(0);
	});
});

test.describe('the filter', () => {
	test('filters by text over name and id, and mirrors it in the URL', async ({ page }) => {
		await openFleet(page);
		const search = page.getByRole('searchbox', { name: 'Filter by name or id' });

		await search.fill('led');
		await expect(page.getByTestId('tile').locator('h2')).toHaveText(['Ledger sync']);
		await expect(page.getByTestId('shown')).toHaveText('1 of 6');
		await expect(page).toHaveURL(/\?q=led$/);
		await expect(search).toBeFocused();

		// By id: no name holds "edi-".
		await search.fill('EDI-');
		await expect(page.getByTestId('tile').locator('h2')).toHaveText(['EDI inbound']);
		await expect(page).toHaveURL(/\?q=EDI-$/);

		await search.fill('');
		await expect(page.getByTestId('tile')).toHaveCount(6);
		await expect(page).toHaveURL(/\/$/);
	});

	test('filters by state, and mirrors it in the URL', async ({ page }) => {
		await openFleet(page);
		const states = page.getByRole('group', { name: 'Filter by state' });
		const failed = states.getByRole('button', { name: /Failed/ });
		const degraded = states.getByRole('button', { name: /Degraded/ });
		await expect(failed).toHaveText(/Failed\s*1/);
		await expect(states.getByRole('button', { name: /Running/ })).toHaveText(/Running\s*3/);

		await failed.click();
		await expect(failed).toHaveAttribute('aria-pressed', 'true');
		await expect(page.getByTestId('tile').locator('h2')).toHaveText(['EDI inbound']);
		await expect(page).toHaveURL(/\?state=failed$/);

		await degraded.click();
		await expect(page.getByTestId('tile').locator('h2')).toHaveText(['EDI inbound', 'Ledger sync']);
		await expect(page).toHaveURL(/\?state=failed(%2C|,)degraded$/);

		await failed.click();
		await expect(failed).toHaveAttribute('aria-pressed', 'false');
		await expect(page.getByTestId('tile').locator('h2')).toHaveText(['Ledger sync']);
	});

	test('a link reproduces the view', async ({ page }) => {
		await openFleet(page, '/?q=in&state=stopped,running');

		await expect(page.getByTestId('tile').locator('h2')).toHaveText(['Invoice export', 'Orders intake', 'Pricing feed']);
		await expect(page.getByRole('searchbox')).toHaveValue('in');
		const states = page.getByRole('group', { name: 'Filter by state' });
		await expect(states.getByRole('button', { pressed: true })).toHaveText([/Running/, /Stopped/]);
		await expect(page.getByTestId('shown')).toHaveText('3 of 6');
	});

	test('follows the tiles as they change state', async ({ page, request }) => {
		await openFleet(page, '/?state=failed');
		await expect(page.getByTestId('tile')).toHaveCount(1);

		await hook(request, 'post', 'integrations/ticker/state', { state: 'failed', reason: 'exited' });

		await expect(page.getByTestId('tile').locator('h2')).toHaveText(['EDI inbound', 'Ticker']);
	});

	test('says when nothing matches, and can be cleared from there', async ({ page }) => {
		await openFleet(page);

		await page.getByRole('searchbox').fill('no such integration');

		const empty = page.getByTestId('empty-filter');
		await expect(empty).toContainText('No integration matches this filter');
		await expect(empty).toContainText('6 integrations are hidden by it.');
		await expect(page.getByTestId('tile')).toHaveCount(0);

		await empty.getByRole('button', { name: 'Clear filter' }).click();
		await expect(page.getByTestId('tile')).toHaveCount(6);
		await expect(page.getByRole('searchbox')).toHaveValue('');
		await expect(page).toHaveURL(/\/$/);
	});

	test('goes back and forward with the history, in the same page', async ({ page }) => {
		await openFleet(page);
		// A link inside the app is a client-side navigation: the router pushes
		// an entry, and back and forward stay in this document. The marker
		// proves that no page was loaded again.
		await page.evaluate(() => {
			(window as Window & { __samePage?: boolean }).__samePage = true;
			const link = document.createElement('a');
			link.href = '/?q=ticker';
			link.textContent = 'Only the ticker';
			link.dataset.testid = 'link';
			link.style.cssText = 'position: fixed; left: 0; bottom: 0; z-index: 9';
			document.getElementById('app')!.append(link);
		});
		await page.getByTestId('link').click();
		await expect(page).toHaveURL(/\?q=ticker$/);
		await expect(page.getByTestId('tile')).toHaveCount(1);
		await expect(page.getByRole('searchbox')).toHaveValue('ticker');

		await page.goBack();
		await expect(page.getByTestId('tile')).toHaveCount(6);
		await expect(page.getByRole('searchbox')).toHaveValue('');

		await page.goForward();
		await expect(page.getByTestId('tile')).toHaveCount(1);
		await expect(page.getByRole('searchbox')).toHaveValue('ticker');

		expect(await page.evaluate(() => (window as Window & { __samePage?: boolean }).__samePage)).toBe(true);
	});
});

test.describe('an empty fleet', () => {
	test('says how to seed an integration', async ({ page, request }) => {
		for (const id of ['edi-inbound', 'invoices', 'ledger-sync', 'orders', 'pricing', 'ticker']) {
			await hook(request, 'delete', `integrations/${id}`);
		}
		await openFleet(page);

		const empty = page.getByTestId('empty-fleet');
		await expect(empty).toContainText('No integrations yet');
		await expect(empty.locator('code').first()).toHaveText('aif serve --seed id=path');
		await expect(page.getByTestId('shown')).toHaveText('0 integrations');

		// And the first one appears by itself.
		await hook(request, 'put', 'integrations/first', { name: 'First', state: 'stopped' });
		await expect(tile(page, 'first')).toBeVisible();
		await expect(empty).toHaveCount(0);
	});
});

test.describe('the keyboard', () => {
	/** Presses Tab and answers what has the focus then. */
	async function tab(page: Page): Promise<string> {
		await page.keyboard.press('Tab');
		return page.evaluate(() => {
			const element = document.activeElement;
			if (!element || element === document.body) return 'body';
			return (
				element.getAttribute('aria-label') ??
				(element as HTMLInputElement).labels?.[0]?.textContent?.trim() ??
				element.textContent?.replace(/\s+/g, ' ').trim() ??
				element.tagName
			);
		});
	}

	test('reaches the filter, the dock, then every tile\'s name, its Play or Stop and its instances, in that order', async ({ page }) => {
		await openFleet(page);

		const order: string[] = [];
		for (let presses = 0; presses < 40; presses++) {
			const focused = await tab(page);
			if (focused === 'body' || order.includes(focused)) break;
			order.push(focused);
		}

		expect(order).toEqual([
			'Filter by name or id',
			'Failed 1',
			'Degraded 1',
			'Starting 0',
			'Stopping 0',
			'Running 3',
			'Stopped 1',
			'Waiting for approval: 0 change requests',
			'Sentinel: off',
			'Your account: local, admin',
			// Before the tiles: with hundreds of them, the dock is still one Tab away.
			'Assistant',
			'New conversation',
			'Conversations',
			'Conversation',
			'Message the assistant',
			// The name opens the integration; the number of instances is one stop.
			'EDI inbound',
			'Stop EDI inbound',
			'Instances of EDI inbound',
			'Invoice export',
			'Play Invoice export',
			'Instances of Invoice export',
			'Ledger sync',
			'Stop Ledger sync',
			'Instances of Ledger sync',
			'Orders intake',
			'Stop Orders intake',
			'Instances of Orders intake',
			'Pricing feed',
			'Stop Pricing feed',
			'Instances of Pricing feed',
			'Ticker',
			'Stop Ticker',
			'Instances of Ticker'
		]);
	});

	test('Stop and Play work from the keyboard, and the focus stays on the button', async ({ page }) => {
		await openFleet(page);
		const ticker = tile(page, 'ticker');
		const button = command(ticker);

		await button.focus();
		expect(await button.evaluate((element) => element.matches(':focus-visible'))).toBe(true);
		expect(await button.evaluate((element) => getComputedStyle(element).outlineStyle)).toBe('solid');

		await page.keyboard.press('Enter');
		await expect(ticker).toHaveAttribute('data-state', 'stopped');
		await expect(button).toBeFocused();
		await expect(button).toHaveText('Play');

		await page.keyboard.press('Space');
		await expect(ticker).toHaveAttribute('data-state', 'running');
		await expect(button).toBeFocused();
	});

	test('the dock opens and closes from the keyboard, beside the grid', async ({ page }) => {
		await openFleet(page);
		const dock = page.getByRole('complementary', { name: 'Assistant' });
		const toggle = dock.getByRole('button', { name: 'Assistant', exact: true });
		const input = dock.getByRole('textbox', { name: 'Message the assistant' });

		// Wide enough: it starts open, beside the grid.
		await expect(toggle).toHaveAttribute('aria-expanded', 'true');
		await expect(input).toBeEnabled();
		// Nothing to send yet.
		await expect(dock.getByRole('button', { name: 'Send' })).toBeDisabled();
		const gridBox = await page.getByTestId('grid').boundingBox();
		const dockBox = await dock.boundingBox();
		expect(dockBox!.x).toBeGreaterThanOrEqual(gridBox!.x + gridBox!.width);

		await toggle.focus();
		await page.keyboard.press('Enter');
		await expect(toggle).toHaveAttribute('aria-expanded', 'false');
		await expect(input).toBeHidden();
		await expect(toggle).toBeFocused();

		await page.keyboard.press('Space');
		await expect(toggle).toHaveAttribute('aria-expanded', 'true');
		await expect(input).toBeVisible();
	});
});

test.describe('the themes', () => {
	test('dark by default, light when the system asks for it', async ({ page }) => {
		const background = () => page.evaluate(() => getComputedStyle(document.body).backgroundColor);

		await page.emulateMedia({ colorScheme: 'dark' });
		await openFleet(page);
		expect(await background()).toBe('rgb(13, 16, 20)');

		await page.emulateMedia({ colorScheme: 'light' });
		expect(await background()).toBe('rgb(238, 241, 244)');
	});

	test('asks nothing of another host', async ({ page }) => {
		const hosts = new Set<string>();
		page.on('request', (request) => hosts.add(new URL(request.url()).host));

		await openFleet(page);
		// The series arrived and was drawn. (The ticker's is flat: a level line
		// has no height, so it is not "visible" to Playwright.)
		await expect(tile(page, 'ticker').locator('path.line')).toHaveAttribute('d', /^M[\d.]+,[\d.]+ L/);

		expect([...hosts]).toEqual([new URL(page.url()).host]);
	});
});
