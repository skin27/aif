// Trace mode, written to hold against the mock and against the real Factory
// (AIF_BASE_URL) with integration `orders` (AIF_E2E_TRACE_INTEGRATION): open
// Trace mode, see the executions or the empty state, and open one if there
// is one, with its path and, when the page may read payloads, a step's
// messages. It uses no hook of the mock and changes nothing.

import { expect, test } from '@playwright/test';
import process from 'node:process';
import { canvasReady } from './design.ts';

const id = process.env.AIF_E2E_TRACE_INTEGRATION ?? 'orders';

// A real Factory asks every instance; a large history is slow to read.
const SETTLES = { timeout: 30_000 };

test('Trace mode: the executions or the empty state, and one opened with its path', async ({ page }) => {
	test.setTimeout(90_000);
	await page.goto(`/i/${id}`);
	await canvasReady(page, 'integration');
	await page.getByTestId('mode-trace').click();
	await expect(page).toHaveURL(new RegExp(`/i/${id}\\?mode=trace$`));
	const panel = page.getByTestId('trace-panel');
	await expect(panel).toBeVisible();
	await expect(page.getByTestId('trace-bar')).toContainText('Read-only');

	// Either executions, or a list that says why it has none: never an error.
	const rows = panel.getByTestId('trace-row');
	const empty = panel.getByTestId('trace-empty');
	await expect
		.poll(async () => (await rows.count()) > 0 || ((await empty.count()) > 0 && !(await empty.innerText()).includes('Reading the executions')), SETTLES)
		.toBe(true);
	if ((await rows.count()) === 0) {
		await expect(empty).toBeVisible();
		return;
	}

	const first = rows.first();
	await first.click();
	await expect(first).toHaveAttribute('aria-current', 'true');
	const selected = panel.getByTestId('trace-selected');
	await expect(selected).toBeVisible();
	// Its path, or a state that says why it cannot be had (expired, gone, still searching).
	const path = selected.getByTestId('trace-path');
	const state = selected.getByTestId('trace-selected-state');
	await expect(path.or(state)).toBeVisible(SETTLES);
	if (await state.isVisible()) return;

	const lit = page.locator('[data-testid="flow-node"][data-lit]');
	await expect(lit.first()).toBeVisible();
	const flow = (await path.locator('li').first().getAttribute('data-flow')) ?? '';
	await path.locator('a').first().click();
	await expect(page).toHaveURL(new RegExp(`/i/${id}/f/${flow}\\?mode=trace&trace=`));
	await canvasReady(page, 'flow');
	const step = page.locator('[data-testid="step-node"][data-lit]').first();
	await expect(step).toBeVisible();
	await step.click();
	const inspector = page.getByTestId('inspector');
	await expect(inspector).toBeVisible();
	// The messages, or why they cannot be read here.
	const messages = inspector.getByTestId('inspector-output');
	const why = inspector.getByTestId('inspector-no-access').or(inspector.getByTestId('inspector-state-note'));
	await expect(messages.or(why)).toBeVisible(SETTLES);
});
