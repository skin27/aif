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

	test('the Trace switch is there and disabled, saying it comes later', async ({ page }) => {
		await open(page, '/i/orders');

		await expect(page.getByTestId('mode-design')).toHaveAttribute('aria-pressed', 'true');
		const trace = page.getByTestId('mode-trace');
		await expect(trace).toBeVisible();
		await expect(trace).toBeDisabled();
		await expect(trace).toHaveAccessibleDescription('Trace arrives in a later slice');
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
		const changed = page.getByTestId('diff-line').filter({ hasNot: page.locator('[data-op="equal"]') });
		await expect(page.locator('[data-testid="diff-line"][data-op="remove"]')).toHaveText(/timer:orders\(period: 1000\) as tick/);
		await expect(page.locator('[data-testid="diff-line"][data-op="add"]')).toHaveText(/timer:orders\(period: 2500\) as tick/);
		await expect(changed.first()).toBeVisible();
		await expect(page.getByTestId('diff-changes')).toContainText('intake / tick');
		await expect(page.getByTestId('diff-fold').first()).toBeVisible();

		// Deploy version 2, confirmed; the tile shows it.
		await versions.first().getByTestId('deploy-version').click();
		const confirm = page.getByTestId('confirm-deploy-version');
		await expect(confirm).toContainText('The running runtime is replaced');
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
		await expect(notes.getByTestId('note-author')).toContainText('By a person');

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
