// The design view of slice 2 against the mock: the two canvases, the drill,
// the draft bar, the sidebar and its four tabs, on integration `orders`
// (examples/orders.dil). Uses the hooks of the mock and is skipped against a
// real Factory; design-core.spec.ts holds what runs against one.

import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import process from 'node:process';
import { canvasReady, draftBar, flowNode, option, sidebar, stepNode, zoomOutOf } from './design.ts';
import { openFleet, tile } from './tiles.ts';

test.skip(Boolean(process.env.AIF_BASE_URL), 'needs the hooks of the mock');

async function reset(request: APIRequestContext) {
	const response = await request.post('/__mock/reset');
	expect(response.ok()).toBe(true);
}

test.beforeEach(async ({ request }) => {
	await reset(request);
});

/** Opens a view and waits for its canvas. */
async function open(page: Page, url: string, kind: 'integration' | 'flow' = url.includes('/f/') ? 'flow' : 'integration') {
	await page.goto(url);
	return canvasReady(page, kind);
}

test.describe('the canvases', () => {
	test('a tile opens its integration: four flows, four message paths between them', async ({ page }) => {
		await openFleet(page);
		await tile(page, 'orders').getByRole('link', { name: 'Orders intake' }).click();

		await expect(page).toHaveURL(/\/i\/orders$/);
		const canvas = await canvasReady(page, 'integration');
		await expect(canvas.getByTestId('flow-node')).toHaveCount(4);
		await expect(canvas.locator('.svelte-flow__edge')).toHaveCount(4);
		await expect(page.getByTestId('crumb-integration')).toHaveText('Orders intake');

		// A flow node: its name and id, entry or not, its steps, live counts.
		const intake = flowNode(page, 'intake');
		await expect(intake).toContainText('Order intake');
		await expect(intake).toContainText('intake');
		await expect(intake.getByTestId('entry-mark')).toBeVisible();
		await expect(intake.getByTestId('step-count')).toHaveText('7 steps');
		await expect(flowNode(page, 'review').getByTestId('entry-mark')).toHaveCount(0);
		await expect(intake.locator('[data-count="processed"]')).not.toHaveText('–');

		// Between flows, an edge names its kind and the URI of the sending step.
		const labels = canvas.getByTestId('flow-edge-label');
		await expect(labels).toHaveCount(4);
		await expect(labels.filter({ hasText: 'queue:review' })).toHaveCount(1);
		await expect(labels.filter({ hasText: 'flowlink' })).toHaveCount(1);
	});

	test('a double click drills into a flow; zooming out and the breadcrumb come back; back and forward work', async ({ page }) => {
		await open(page, '/i/orders');

		await flowNode(page, 'fulfil').dblclick();
		await expect(page).toHaveURL(/\/i\/orders\/f\/fulfil$/);
		const flow = await canvasReady(page, 'flow');
		await expect(flow.getByTestId('step-node')).toHaveCount(3);
		await expect(page.getByTestId('crumb-flow')).toContainText('Fulfil orders');

		await zoomOutOf(page, flow);
		await expect(page).toHaveURL(/\/i\/orders\?select=fulfil$/);
		await canvasReady(page, 'integration');
		await expect(flowNode(page, 'fulfil')).toHaveClass(/selected/);

		await flowNode(page, 'fulfil').dblclick();
		await expect(page).toHaveURL(/\/f\/fulfil$/);
		await canvasReady(page, 'flow');
		await page.getByTestId('crumb-integration').click();
		await expect(page).toHaveURL(/\/i\/orders\?select=fulfil$/);

		await page.goBack();
		await expect(page).toHaveURL(/\/f\/fulfil$/);
		await canvasReady(page, 'flow');
		await page.goForward();
		await expect(page).toHaveURL(/\/i\/orders\?select=fulfil$/);
		await expect(sidebar(page).getByTestId('subject-title')).toHaveText('Fulfil orders');
	});

	test('zooming in past the threshold with the pointer over a flow drills into it', async ({ page }) => {
		await open(page, '/i/orders');
		const box = await flowNode(page, 'review').boundingBox();
		if (!box) throw new Error('review is not on screen');
		await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);

		for (let turn = 0; turn < 40 && !/\/f\//.test(new URL(page.url()).pathname); turn++) {
			await page.mouse.wheel(0, -240);
			await page.waitForTimeout(60);
		}
		// The wheel goes on for a moment after the flow opened, as a trackpad's
		// does: it must not stop the new canvas's first fit halfway.
		await page.mouse.wheel(0, -240);

		await expect(page).toHaveURL(/\/i\/orders\/f\/review$/);
		await canvasReady(page, 'flow');
	});

	test('a step node shows its kind as a shape and a word, its function as a chip; branches carry their rule', async ({ page }) => {
		const canvas = await open(page, '/i/orders/f/intake');

		await expect(canvas.getByTestId('step-node')).toHaveCount(7);
		const router = stepNode(page, 'by-amount');
		await expect(router).toHaveAttribute('data-kind', 'router');
		await expect(router.locator('svg.kind')).toHaveAttribute('data-kind', 'router');
		await expect(router).toContainText('Router');
		await expect(router.getByTestId('function-chip')).toHaveText('content');
		await expect(stepNode(page, 'retry')).toContainText('Error handler');

		const branches = canvas.getByTestId('edge-label');
		await expect(branches.filter({ hasText: 'otherwise' })).toHaveCount(1);
		const when = branches.filter({ hasText: /^when / });
		await expect(when).toHaveCount(1);
		await expect(when).toHaveAttribute('title', 'simple ${header.amount} > 50');
	});

	test('a link reproduces the view: canvas, selection and tab', async ({ page }) => {
		await open(page, '/i/orders/f/intake?step=tick&tab=notes');

		await expect(stepNode(page, 'tick')).toHaveClass(/selected/);
		await expect(sidebar(page).getByTestId('subject-title')).toHaveText('tick');
		await expect(page.getByTestId('tab-notes')).toHaveAttribute('aria-selected', 'true');
	});

	test('asks nothing of another host: the layout worker and ELK come from the Factory', async ({ page }) => {
		const hosts = new Set<string>();
		const workers: string[] = [];
		page.on('request', (request) => hosts.add(new URL(request.url()).host));
		page.on('worker', (worker) => workers.push(worker.url()));

		await open(page, '/i/orders');
		await open(page, '/i/orders/f/intake?step=tick');
		await expect(option(page, 'period')).toBeVisible();

		expect([...hosts]).toEqual([new URL(page.url()).host]);
		expect(workers.length).toBeGreaterThan(0);
		for (const url of workers) expect(new URL(url).host).toBe(new URL(page.url()).host);
	});

	test('the Design / Trace switch is mirrored in the URL, and back and forward follow it', async ({ page }) => {
		await open(page, '/i/orders');

		await expect(page.getByTestId('mode-design')).toHaveAttribute('aria-pressed', 'true');
		const trace = page.getByTestId('mode-trace');
		await expect(trace).toBeEnabled();
		await trace.click();
		await expect(page).toHaveURL(/\/i\/orders\?mode=trace$/);
		await expect(trace).toHaveAttribute('aria-pressed', 'true');
		await expect(page.getByTestId('trace-panel')).toBeVisible();
		await page.goBack();
		await expect(page).toHaveURL(/\/i\/orders$/);
		await expect(page.getByTestId('mode-design')).toHaveAttribute('aria-pressed', 'true');
		await expect(page.getByTestId('sidebar')).toBeVisible();
	});
});

test.describe('editing, saving and deploying', () => {
	test('change period of tick: a draft with one change, the node marked', async ({ page }) => {
		await open(page, '/i/orders/f/intake');
		await stepNode(page, 'tick').click();
		await expect(page).toHaveURL(/\?step=tick$/);

		const period = option(page, 'period');
		await expect(period).toHaveAttribute('data-set', '');
		const input = period.getByRole('spinbutton');
		await expect(input).toHaveValue('1000');
		await input.fill('2500');
		await input.press('Enter');

		await expect(draftBar(page)).toHaveAttribute('data-draft', '');
		await expect(draftBar(page).getByTestId('change-count')).toHaveText('1 change');
		await expect(draftBar(page).getByTestId('validity')).toContainText('Valid');
		await expect(stepNode(page, 'tick')).toHaveAttribute('data-change', 'changed');
		await expect(stepNode(page, 'tick').getByTestId('change-mark')).toHaveText('changed');
		await expect(input).toHaveValue('2500');
		// The tile says there is a draft.
		await page.getByRole('link', { name: 'Factory' }).click();
		await expect(tile(page, 'orders').getByTestId('draft-mark')).toBeVisible();
		await page.goBack();
		await expect(flowNode(page, 'intake').or(stepNode(page, 'tick'))).toBeVisible();
	});

	test('the whole round: an unknown option, its diagnostic, a fix, save as v2, the diff, deploy', async ({ page }) => {
		// A change through the form first.
		await open(page, '/i/orders/f/intake?step=tick');
		const input = option(page, 'period').getByRole('spinbutton');
		await input.fill('2500');
		await input.press('Enter');
		await expect(draftBar(page).getByTestId('change-count')).toHaveText('1 change');

		// Then an option the catalog does not list, through the source editor.
		await page.getByTestId('crumb-integration').click();
		await canvasReady(page, 'integration');
		// The flow that was open is selected; the empty pane selects the integration.
		await expect(page).toHaveURL(/\?select=intake$/);
		await page.locator('.svelte-flow__pane').click({ position: { x: 8, y: 8 } });
		await expect(page).toHaveURL(/\/i\/orders$/);
		await expect(page.getByTestId('tab-config')).toHaveAttribute('aria-selected', 'true');
		const source = page.getByTestId('source-text');
		await expect(source).toHaveValue(/timer:orders\(period: 2500\) as tick/);
		const text = await source.inputValue();
		await source.fill(text.replace('log(showBody: true, showHeaders: false) as done', 'log(showBody: true, showHeaders: false, level: "loud") as done'));
		await page.getByTestId('apply-source').click();

		await expect(draftBar(page).getByTestId('validity')).toHaveText(/1 error/);
		await expect(draftBar(page).getByTestId('save')).toBeDisabled();
		await expect(flowNode(page, 'fulfil').getByTestId('diagnostics-badge')).toHaveAttribute('data-errors', '1');
		await expect(page.getByTestId('source-diagnostics')).toContainText('log: unknown option level');

		// The error in the bar leads to the step and the field of the option.
		await draftBar(page).getByTestId('draft-diagnostics').getByRole('button').first().click();
		await expect(page).toHaveURL(/\/f\/fulfil\?step=done$/);
		await canvasReady(page, 'flow');
		await expect(stepNode(page, 'done').getByTestId('diagnostics-badge')).toHaveAttribute('data-errors', '1');
		const level = option(page, 'level');
		await expect(level.getByTestId('option-diagnostics')).toContainText('log: unknown option level');
		await expect(level.getByRole('textbox')).toBeFocused();

		// The fix: remove it.
		await level.getByTestId('reset').click();
		await expect(draftBar(page).getByTestId('validity')).toContainText('Valid');
		await expect(stepNode(page, 'done').getByTestId('diagnostics-badge')).toHaveCount(0);

		// Save as version 2 with a message.
		await draftBar(page).getByTestId('save-message').fill('Tick every 2.5 seconds');
		await expect(draftBar(page).getByTestId('save')).toHaveText('Save as v2');
		await draftBar(page).getByTestId('save').click();
		await expect(draftBar(page)).not.toHaveAttribute('data-draft', '');
		await expect(draftBar(page)).toContainText('Version 2');
		await expect(draftBar(page)).toContainText('not deployed');

		// The diff between 1 and 2 shows the changed line.
		await page.getByTestId('tab-version').click();
		const versions = sidebar(page).getByTestId('version');
		await expect(versions).toHaveCount(2);
		await expect(versions.first()).toContainText('Tick every 2.5 seconds');
		await expect(versions.nth(1).getByTestId('deployed-mark')).toBeVisible();
		await expect(page.getByTestId('diff-from')).toHaveValue('1');
		await expect(page.getByTestId('diff-to')).toHaveValue('2');
		// Exactly the one line changed: removed, then added.
		const changed = page.locator('[data-testid="diff-line"]:not([data-op="equal"])');
		await expect(changed).toHaveCount(2);
		await expect(changed.nth(0)).toHaveAttribute('data-op', 'remove');
		await expect(changed.nth(0)).toHaveText(/timer:orders\(period: 1000\) as tick/);
		await expect(changed.nth(1)).toHaveAttribute('data-op', 'add');
		await expect(changed.nth(1)).toHaveText(/timer:orders\(period: 2500\) as tick/);
		await expect(page.getByTestId('diff-changes')).toContainText('intake / tick');
		await expect(page.getByTestId('diff-fold').first()).toBeVisible();

		// Deploy version 2, confirmed; the tile shows it.
		await versions.first().getByTestId('deploy-version').click();
		const confirm = page.getByTestId('confirm-deploy-version');
		// Orders starts with a timer, a singleton: the old instance stops before the new one starts.
		await expect(confirm).toContainText('The running instance is replaced: the old one drains and stops');
		await confirm.getByTestId('confirm').click();
		await expect(versions.first().getByTestId('deployed-mark')).toBeVisible();

		await page.getByRole('link', { name: 'Factory' }).click();
		await expect(tile(page, 'orders').getByTestId('deployed-version')).toHaveText('v2');
		await expect(tile(page, 'orders').getByTestId('saved-mark')).toHaveCount(0);
	});

	test('a saved version that is not deployed is marked on its tile', async ({ page, request }) => {
		await request.post('/__mock/integrations/orders/version', { data: { message: 'Elsewhere' } });
		await openFleet(page);

		await expect(tile(page, 'orders').getByTestId('saved-mark')).toHaveText('v2 saved');
		await expect(tile(page, 'orders').getByTestId('deployed-version')).toHaveText('v1');
	});

	test('a 409 on save says why and offers to discard', async ({ page, request }) => {
		await open(page, '/i/orders/f/intake?step=tick');
		const input = option(page, 'period').getByRole('spinbutton');
		await input.fill('2500');
		await input.press('Enter');
		await expect(draftBar(page).getByTestId('change-count')).toHaveText('1 change');

		await request.post('/__mock/integrations/orders/version', { data: { message: 'Elsewhere' } });
		await draftBar(page).getByTestId('save').click();

		const problem = page.getByTestId('draft-problem');
		await expect(problem).toHaveAttribute('data-kind', 'stale');
		await expect(problem).toContainText('another version was saved since');
		await problem.getByTestId('problem-discard').click();
		await page.getByTestId('confirm-discard').getByTestId('confirm').click();
		await expect(draftBar(page)).not.toHaveAttribute('data-draft', '');
		await expect(draftBar(page)).toContainText('Version 2');
	});

	test('an older version is read-only', async ({ page, request }) => {
		await request.post('/__mock/integrations/orders/version', {});
		await open(page, '/i/orders/f/intake?step=tick&rev=1');

		await expect(draftBar(page).getByTestId('read-only')).toBeVisible();
		await expect(page.getByTestId('config-read-only')).toBeVisible();
		await expect(option(page, 'period').getByRole('spinbutton')).toHaveAttribute('readonly', '');
		await expect(page.getByTestId('revision-picker')).toHaveValue('1');
	});
});

test.describe('the sidebar', () => {
	test('Config of a step: what it sets first, the rest under More options, defaults as hints', async ({ page }) => {
		await open(page, '/i/orders/f/fulfil?step=done');

		const config = page.getByTestId('step-config');
		const primary = config.locator(':scope > .fields [data-testid="option"]');
		await expect(primary).toHaveCount(2);
		await expect(option(page, 'showBody').getByRole('switch')).toHaveAttribute('aria-checked', 'true');
		await expect(option(page, 'showHeaders').getByRole('switch')).toHaveAttribute('aria-checked', 'false');
		const more = page.getByTestId('more-options');
		await expect(more).toContainText('More options (1)');
		await more.locator('summary').click();
		await expect(option(page, 'showException').getByRole('switch')).toContainText('(default)');

		// A switch commits at once.
		await option(page, 'showBody').getByRole('switch').click();
		await expect(draftBar(page).getByTestId('change-count')).toHaveText('1 change');
		await expect(option(page, 'showBody').getByRole('switch')).toHaveAttribute('aria-checked', 'false');
	});

	test('Config of a step with a list option: the list as JSON, read-only; the other options editable', async ({ page }) => {
		await open(page, '/i/pricing/f/main?step=currencies');

		const value = option(page, 'value');
		const json = value.getByTestId('option-json');
		await expect(json).toHaveValue('[\n  "EUR",\n  "USD"\n]');
		await expect(json).toHaveAttribute('readonly', '');
		await expect(value.getByTestId('option-structured')).toContainText('Change it in the source');
		await expect(value.getByTestId('reset')).toHaveCount(0);

		const name = option(page, 'name').getByRole('textbox');
		await name.fill('rates');
		await name.press('Enter');
		await expect(draftBar(page).getByTestId('change-count')).toHaveText('1 change');
		await expect(draftBar(page).getByTestId('validity')).toContainText('Valid');
		await expect(json).toHaveValue('[\n  "EUR",\n  "USD"\n]');
	});

	test('Config of an error handler: its options as plain keys and values', async ({ page }) => {
		await open(page, '/i/orders/f/intake?step=retry');

		await expect(page.getByTestId('step-config')).toContainText('has no entry in the catalog');
		await expect(option(page, 'maximumRedeliveries').getByRole('textbox')).toHaveValue('2');
	});

	test('Config of a flow: its name, id, entry flag and options, read-only', async ({ page }) => {
		await open(page, '/i/orders?select=intake');

		await expect(page.getByTestId('flow-config')).toContainText('Order intake');
		await expect(page.getByTestId('flow-entry')).toContainText('Yes');
		await expect(sidebar(page).getByTestId('open-flow')).toHaveAttribute('href', '/i/orders/f/intake');
	});

	test('Stats: counts and a chart for the integration and a flow, one line for a step', async ({ page }) => {
		const flowStats = page.waitForRequest((r) => r.url().includes('/api/integrations/orders/stats') && r.url().includes('flow=review'));
		await open(page, '/i/orders?select=review&tab=stats');
		await flowStats;
		await expect(page.getByTestId('stats-chart')).toBeVisible();
		await expect(page.getByTestId('stats-counts')).not.toContainText('–');

		await open(page, '/i/orders/f/intake?step=tick&tab=stats');
		await expect(page.getByTestId('step-stats')).toHaveText('Per-step statistics come with message history in a later slice.');
	});

	test('Notes: add, edit and delete the note of a step, shown as text', async ({ page }) => {
		await open(page, '/i/orders/f/intake?step=tick&tab=notes');
		const notes = page.getByTestId('notes');
		await expect(notes).toContainText('No note on this step.');

		await notes.getByTestId('note-add').click();
		await notes.getByTestId('note-text').fill('Ticks **every** second <b>bold?</b>');
		await notes.getByTestId('note-save').click();
		await expect(notes.getByTestId('note-body')).toHaveText('Ticks **every** second <b>bold?</b>');
		await expect(notes.locator('b')).toHaveCount(0);
		// Written by a person: in open mode, the user local.
		await expect(notes.getByTestId('note-author')).toContainText('By local');

		await notes.getByTestId('note-edit').click();
		await notes.getByTestId('note-text').fill('Ticks every second.');
		await notes.getByTestId('note-save').click();
		await expect(notes.getByTestId('note-body')).toHaveText('Ticks every second.');

		// Another target has its own note.
		await page.getByTestId('crumb-integration').click();
		await expect(page.getByTestId('notes')).toContainText('No note on this flow.');
		await page.goBack();
		await expect(page.getByTestId('note-body')).toHaveText('Ticks every second.');

		await page.getByTestId('note-delete').click();
		await page.getByTestId('confirm-delete-note').getByTestId('confirm').click();
		await expect(page.getByTestId('notes')).toContainText('No note on this step.');
	});

	test('untrusted text stays text: a note and a diagnostic with markup', async ({ page }) => {
		await open(page, '/i/orders?tab=config');
		const source = page.getByTestId('source-text');
		const text = await source.inputValue();
		await source.fill(text.replace('-> log(showBody: true, showHeaders: false) as done', '-> log(showBody: true, showHeaders: false, x: "<img src=x onerror=alert(1)>") as done'));
		await page.getByTestId('apply-source').click();
		await expect(page.getByTestId('source-diagnostics')).toContainText('unknown option x');
		await expect(page.locator('img[src="x"]')).toHaveCount(0);
	});
});

test.describe('the keyboard', () => {
	test('reaches the draft bar and the sidebar, and moves between tabs with the arrows', async ({ page }) => {
		await open(page, '/i/orders/f/intake?step=tick');
		const input = option(page, 'period').getByRole('spinbutton');
		await input.fill('2500');
		await input.press('Enter');
		await expect(draftBar(page).getByTestId('change-count')).toHaveText('1 change');

		await page.locator('body').click({ position: { x: 1, y: 1 } });
		const reached = new Set<string>();
		for (let presses = 0; presses < 60; presses++) {
			await page.keyboard.press('Tab');
			const id = await page.evaluate(() => document.activeElement?.getAttribute('data-testid') ?? document.activeElement?.id ?? '');
			if (id) reached.add(id);
			if (reached.has('tab-config') && reached.has('save-message') && reached.has('discard')) break;
		}
		expect([...reached]).toEqual(expect.arrayContaining(['revision-picker', 'save-message', 'save', 'discard', 'tab-config']));

		await page.getByTestId('tab-config').focus();
		await page.keyboard.press('ArrowRight');
		await expect(page.getByTestId('tab-stats')).toBeFocused();
		await expect(page.getByTestId('tab-stats')).toHaveAttribute('aria-selected', 'true');
		await expect(page).toHaveURL(/tab=stats/);
		await page.keyboard.press('End');
		await expect(page.getByTestId('tab-notes')).toBeFocused();

		// A step can be chosen on the canvas with the keyboard.
		await stepNode(page, 'amount').locator('xpath=..').focus();
		await page.keyboard.press('Enter');
		await expect(page).toHaveURL(/step=amount/);
	});
});


// --- failures, timing and focus -----------------------------------------------

/** Queues a one-time failure of a route of the mock. */
async function failNext(request: APIRequestContext, route: string, data: object = {}) {
	const response = await request.post('/__mock/fail-next', {
		data: { route, status: 503, title: 'Service Unavailable', detail: 'The workbench cannot be reached.', code: 'workbench-unavailable', ...data }
	});
	expect(response.ok()).toBe(true);
}

/** Makes a draft of orders with period 2500, through the API. */
async function makeDraft(request: APIRequestContext) {
	const response = await request.post('/api/integrations/orders/draft/edits', {
		data: { edits: [{ op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value: 2500 }] }
	});
	expect(response.ok()).toBe(true);
}

/** Replaces the source of the draft of orders, through the API. */
async function putSource(request: APIRequestContext, change: (source: string) => string) {
	const version = (await (await request.get('/api/integrations/orders/versions/1')).json()) as { canonical: string };
	const response = await request.put('/api/integrations/orders/draft', { data: { source: change(version.canonical) } });
	expect(response.ok()).toBe(true);
}

test.describe('reads that fail are tried again', () => {
	test('a draft hidden by a failed read shows up by itself, without a reload', async ({ page, request }) => {
		await makeDraft(request);
		await failNext(request, 'draft');
		await page.goto('/i/orders/f/intake?step=tick');

		// Nothing is shown as if there were no draft.
		await expect(draftBar(page).getByTestId('draft-unknown')).toContainText('The workbench cannot be reached.');
		await expect(page.getByTestId('canvas-state')).toContainText('Whether there is a draft cannot be read');

		await expect(draftBar(page)).toHaveAttribute('data-draft', '');
		await expect(draftBar(page).getByTestId('change-count')).toHaveText('1 change');
		await canvasReady(page, 'flow');
		await expect(option(page, 'period').getByRole('spinbutton')).toHaveValue('2500');
	});

	test('Try again now reads the draft at once', async ({ page, request }) => {
		await failNext(request, 'draft');
		await failNext(request, 'draft');
		await page.goto('/i/orders');
		await expect(draftBar(page).getByTestId('draft-unknown')).toBeVisible();

		// The second failure may already be spent by the first try of its own.
		await expect(async () => {
			await page.getByTestId('draft-retry').click({ timeout: 1000 });
			await expect(draftBar(page)).toContainText('Version 1', { timeout: 1000 });
		}).toPass({ timeout: 10_000 });
		await canvasReady(page, 'integration');
	});

	test('a version that failed to load is shown once it can be read', async ({ page, request }) => {
		await failNext(request, 'version');
		await page.goto('/i/orders');

		await expect(page.getByTestId('canvas-state')).toContainText('The graph cannot be shown');
		await canvasReady(page, 'integration');
		await expect(page.getByTestId('flow-node')).toHaveCount(4);
	});

	test('a catalog entry that failed is asked for again, and the form appears', async ({ page, request }) => {
		await failNext(request, 'catalog');
		await page.goto('/i/orders/f/intake?step=tick');

		await expect(page.getByTestId('catalog-problem')).toContainText('The workbench cannot be reached.');
		await expect(option(page, 'period').getByRole('spinbutton')).toHaveValue('1000');
		await expect(page.getByTestId('catalog-problem')).toHaveCount(0);
	});

	test('a diff that failed can be asked for again', async ({ page, request }) => {
		await makeDraft(request);
		await failNext(request, 'diff');
		await open(page, '/i/orders?tab=version');

		await expect(page.getByTestId('diff-problem')).toContainText('The workbench cannot be reached.');
		await page.getByTestId('diff-retry').click();
		await expect(page.locator('[data-testid="diff-line"][data-op="add"]')).toHaveText(/period: 2500/);
	});
});

test.describe('an answer that arrives after the user left', () => {
	test('a slow save does not pull the user back from the fleet', async ({ page }) => {
		let release!: () => void;
		const held = new Promise<void>((resolve) => (release = resolve));
		await page.route('**/api/integrations/orders/draft/save', async (route) => {
			await held;
			await route.continue();
		});
		await open(page, '/i/orders/f/intake?step=tick');
		const input = option(page, 'period').getByRole('spinbutton');
		await input.fill('2500');
		await input.press('Enter');
		await expect(draftBar(page).getByTestId('change-count')).toHaveText('1 change');

		await draftBar(page).getByTestId('save').click();
		await page.getByRole('link', { name: 'Factory' }).click();
		await expect(page).toHaveURL(/\/$/);
		release();

		await expect(tile(page, 'orders').getByTestId('saved-mark')).toHaveText('v2 saved');
		// On purpose a plain wait: the assertion is that nothing happens in it.
		await page.waitForTimeout(800);
		await expect(page).toHaveURL(/\/$/);
	});

	test('a drill whose animation is cut short by the breadcrumb does not open the flow', async ({ page }) => {
		await open(page, '/i/orders');

		await flowNode(page, 'fulfil').dblclick();
		await page.getByRole('link', { name: 'Factory' }).click();
		await expect(page).toHaveURL(/\/$/);

		await page.waitForTimeout(800);
		await expect(page).toHaveURL(/\/$/);
	});
});

test.describe('problems with what they say', () => {
	test('a deploy refused with 422 lists its diagnostics', async ({ page, request }) => {
		await request.post('/__mock/integrations/orders/version', {});
		await failNext(request, 'deploy', {
			status: 422,
			title: 'Unprocessable Entity',
			detail: 'The version does not pass validation.',
			code: 'invalid-document',
			diagnostics: [{ severity: 'error', code: 'unknown-option', message: 'timer: unknown option x', flow: 'intake', step: 'tick', option: 'x' }]
		});
		await open(page, '/i/orders');

		await draftBar(page).getByTestId('deploy-shown').click();
		await page.getByTestId('confirm-deploy').getByTestId('confirm').click();

		const refused = draftBar(page).getByTestId('deploy-problem');
		await expect(refused).toContainText('The version does not pass validation.');
		await expect(refused.getByTestId('deploy-diagnostics')).toContainText('timer: unknown option x');
	});

	test('a field says the detail of a refused edit, not only its status text', async ({ page }) => {
		await page.route('**/api/integrations/orders/draft/edits', (route) =>
			route.fulfill({
				status: 503,
				contentType: 'application/problem+json',
				body: JSON.stringify({ title: 'Service Unavailable', status: 503, detail: 'The workbench cannot be reached.', code: 'workbench-unavailable' })
			})
		);
		await open(page, '/i/orders/f/intake?step=tick');
		const input = option(page, 'period').getByRole('spinbutton');
		await input.fill('2500');
		await input.press('Enter');

		await expect(option(page, 'period').getByRole('alert')).toHaveText('Service Unavailable: The workbench cannot be reached.');
	});

	test('a draft that does not parse says so where its steps would be edited', async ({ page, request }) => {
		await putSource(request, (source) => `${source}\n{`);
		await open(page, '/i/orders/f/intake?step=tick');

		await expect(page.getByTestId('config-read-only')).toContainText('The draft does not parse');
		await expect(page.getByTestId('config-read-only').getByRole('link', { name: 'source of the integration' })).toBeVisible();
	});

	test('a value its input cannot show is shown as written, with the diagnostic beside it', async ({ page, request }) => {
		await putSource(request, (source) =>
			source
				.replace('timer:orders(period: 1000) as tick', 'timer:orders(period: "5s") as tick')
				.replace('setbody(language: "simple", expression: \'{"id"', 'setbody(language: "groovy", expression: \'{"id"')
		);
		await open(page, '/i/orders/f/intake?step=tick');

		const period = option(page, 'period');
		await expect(period.getByRole('textbox')).toHaveValue('5s');
		await expect(period.getByTestId('option-foreign')).toContainText('not a whole number');
		await expect(period.getByTestId('option-diagnostics')).toContainText('must be a whole number');

		await open(page, '/i/orders/f/intake?step=make-order');
		const language = option(page, 'language').getByRole('combobox');
		await expect(language).toHaveValue('groovy');
		await expect(option(page, 'language').getByTestId('foreign-choice')).toHaveText('groovy (not one of the choices)');
	});
});

test.describe('timing of edits', () => {
	test('a quick retype back to the earlier value is sent too', async ({ page, request }) => {
		const held: (() => void)[] = [];
		await page.route('**/api/integrations/orders/draft/edits', async (route) => {
			await new Promise<void>((resolve) => held.push(resolve));
			await route.continue();
		});
		await open(page, '/i/orders/f/intake?step=tick');
		const input = option(page, 'period').getByRole('spinbutton');

		await input.fill('2000');
		await input.press('Enter');
		await input.fill('1000');
		await input.press('Enter');
		await expect.poll(() => held.length).toBe(1);
		held.shift()!();
		await expect.poll(() => held.length).toBe(1);
		held.shift()!();

		await expect(draftBar(page).getByTestId('change-count')).toHaveText('0 changes');
		const draft = (await (await request.get('/api/integrations/orders/draft')).json()) as {
			graph: { flows: { id: string; steps: { id: string; options: Record<string, unknown> }[] }[] };
		};
		expect(draft.graph.flows[0]?.steps[0]?.options.period).toBe(1000);
	});

	test('Save clicked while an edit is on its way is queued behind it', async ({ page, request }) => {
		await makeDraft(request);
		let release!: () => void;
		const held = new Promise<void>((resolve) => (release = resolve));
		await page.route('**/api/integrations/orders/draft/edits', async (route) => {
			await held;
			await route.continue();
		});
		await open(page, '/i/orders/f/intake?step=tick');
		const input = option(page, 'period').getByRole('spinbutton');

		await input.fill('3000');
		// Leaving the field commits it; the click on Save comes right after.
		await draftBar(page).getByTestId('save').click();
		release();

		await expect(draftBar(page)).toContainText('Version 2');
		const version = (await (await request.get('/api/integrations/orders/versions/2')).json()) as { canonical: string };
		expect(version.canonical).toContain('timer:orders(period: 3000) as tick');
	});
});

test.describe('the source editor keeps what is not applied', () => {
	test('across a change of selection, and never under the name of another revision', async ({ page, request }) => {
		await request.post('/__mock/integrations/orders/version', {});
		await open(page, '/i/orders');
		const source = page.getByTestId('source-text');
		await expect(page.getByTestId('source-label')).toContainText('version 2');
		await source.fill(`${await source.inputValue()}\n# a note of mine`);

		// Another selection keeps it, and says so.
		await flowNode(page, 'intake').click();
		await expect(sidebar(page).getByTestId('source-unapplied')).toBeVisible();
		await page.locator('.svelte-flow__pane').click({ position: { x: 8, y: 8 } });
		await expect(source).toHaveValue(/# a note of mine$/);

		// Another revision: its own source under its own name, the kept text announced.
		await page.getByTestId('revision-picker').selectOption('1');
		await expect(page.getByTestId('source-label')).toContainText('version 1');
		await expect(source).not.toHaveValue(/# a note of mine/);
		await expect(page.getByTestId('source-kept')).toContainText('version 2');
		await page.getByRole('button', { name: 'Show version 2' }).click();
		await expect(page.getByTestId('source-label')).toContainText('version 2');
		await expect(source).toHaveValue(/# a note of mine$/);

		// The source editor's Revert, not the one of the bounds of scaling above it.
		await page.getByTestId('source-editor').getByRole('button', { name: 'Revert' }).click();
		await expect(source).not.toHaveValue(/# a note of mine/);
	});
});

test.describe('the focus after an action', () => {
	test('goes to the status after Save, to the bar after Discard, and to the lines a fold opened', async ({ page, request }) => {
		await makeDraft(request);
		await open(page, '/i/orders');
		await draftBar(page).getByTestId('save').click();
		await expect(page.getByTestId('saved-status')).toBeFocused();

		await makeDraft(request);
		await expect(draftBar(page)).toHaveAttribute('data-draft', '');
		await draftBar(page).getByTestId('discard').click();
		await page.getByTestId('confirm-discard').getByTestId('confirm').click();
		await expect(page.locator('#draft-bar-heading')).toBeFocused();
		await expect(page.locator('#draft-bar-heading')).toHaveText('Version 2');

		await page.getByTestId('tab-version').click();
		const fold = page.getByTestId('diff-fold').first();
		await fold.click();
		const focused = await page.evaluate(() => document.activeElement?.getAttribute('data-testid'));
		expect(focused).toBe('diff-line');
	});
});
