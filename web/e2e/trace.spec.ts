// Slice 5 against the mock: Trace mode on both canvases, the execution
// list with its filters and live tail, the inspector, replay with a dry run
// first, runs in the sandbox, payloads shared with the assistant, a replay
// the assistant proposes, the trace profile, and what a user without access
// to payloads sees. Uses the hooks of the mock and is skipped against a real
// Factory; trace-core.spec.ts holds what runs against one.

import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import process from 'node:process';
import { ask, card, dock, openDock } from './assistant.ts';
import { canvasReady, flowNode, sidebar, stepNode } from './design.ts';

test.skip(Boolean(process.env.AIF_BASE_URL), 'needs the hooks of the mock');

async function hook(request: APIRequestContext, path: string, data: object = {}) {
	const response = await request.post(`/__mock/${path}`, { data });
	expect(response.ok(), `/__mock/${path}`).toBe(true);
	return response;
}

type Listed = { id: string; status: string; flow: string; messageId: string; instance: string; replayed?: boolean };

/** The executions the mock holds for an integration. */
async function executions(request: APIRequestContext, id = 'orders'): Promise<Listed[]> {
	const response = await hook(request, `integrations/${id}/traces`);
	return ((await response.json()) as { traces: Listed[] }).traces;
}

async function failedId(request: APIRequestContext): Promise<string> {
	const failed = (await executions(request)).find((trace) => trace.status === 'failed' && trace.messageId === 'ORD-FAIL');
	if (!failed) throw new Error('the mock has no failed execution');
	return failed.id;
}

function panel(page: Page) {
	return page.getByTestId('trace-panel');
}

function rows(page: Page) {
	return panel(page).getByTestId('trace-row');
}

/** Opens a view in Trace mode and waits for its list and its canvas. */
async function openTrace(page: Page, url: string) {
	await page.goto(url);
	await expect(panel(page)).toBeVisible();
	await expect(panel(page).getByTestId('trace-live')).toHaveAttribute('data-live', 'live');
	await expect(rows(page).first()).toBeVisible();
	await canvasReady(page, url.includes('/f/') ? 'flow' : 'integration');
}

test.beforeEach(async ({ request }) => {
	await hook(request, 'reset');
});

test.describe('finding a failure', () => {
	test('find the failing execution, light its path, open the failed step, see input, output and the diff', async ({ page }) => {
		await openTrace(page, '/i/orders?mode=trace');
		await expect(page.getByTestId('mode-trace')).toHaveAttribute('aria-pressed', 'true');

		// The list: newest first; filter it to what failed.
		await panel(page).getByTestId('filter-status').selectOption('failed');
		await panel(page).getByTestId('filter-apply').click();
		await expect(rows(page)).toHaveCount(1);
		const failed = rows(page).first();
		await expect(failed).toHaveAttribute('data-status', 'failed');
		await expect(failed.getByTestId('trace-row-error')).toContainText('fulfil/ask-price: flowlink price: step total');
		await failed.click();
		await expect(page).toHaveURL(/mode=trace&trace=/);
		await expect(failed).toHaveAttribute('aria-current', 'true');

		// The integration canvas lights the flows its message went through.
		await expect(flowNode(page, 'intake')).toHaveAttribute('data-lit', 'ok');
		await expect(flowNode(page, 'fulfil')).toHaveAttribute('data-lit', 'failed');
		await expect(flowNode(page, 'review')).toHaveAttribute('data-off-path', '');
		await expect(flowNode(page, 'fulfil').getByTestId('node-error')).toContainText('is not a number');
		await expect(flowNode(page, 'intake').getByTestId('node-duration')).toHaveText(/ms$/);

		// Into fulfil: the steps, the failed one marked with its error.
		await flowNode(page, 'fulfil').dblclick();
		await expect(page).toHaveURL(/\/i\/orders\/f\/fulfil\?mode=trace&trace=/);
		await canvasReady(page, 'flow');
		const ask = stepNode(page, 'ask-price');
		await expect(ask).toHaveAttribute('data-lit', 'failed');
		await expect(ask.getByTestId('node-outcome')).toHaveText('Failed');
		await expect(ask.getByTestId('node-error')).toContainText('"seventy" is not a number');
		await expect(stepNode(page, 'next')).toHaveAttribute('data-lit', 'passed');
		await expect(stepNode(page, 'done')).toHaveAttribute('data-off-path', '');

		// Open it: input left, output right, headers under the body.
		await ask.click();
		const inspector = page.getByTestId('inspector');
		await expect(inspector).toBeVisible();
		await expect(inspector.getByTestId('inspector-error')).toContainText('"seventy" is not a number');
		const input = inspector.getByTestId('input-message');
		const output = inspector.getByTestId('output-message');
		await expect(input.getByTestId('body-kind')).toHaveText('JSON');
		await expect(input.getByTestId('body-text')).toContainText('"amount": "seventy"');
		await expect(input.locator('[data-testid="header"][data-name="Authorization"]').getByTestId('header-masked')).toBeVisible();
		await expect(input.getByTestId('message-notes')).toContainText('Masked: Authorization is a credential');
		await expect(output.getByTestId('body-text')).toBeVisible();

		await inspector.getByTestId('inspector-diff-toggle').click();
		const diff = inspector.getByTestId('message-diff');
		await expect(diff).toBeVisible();
		await expect(diff.getByTestId('diff-same')).toBeVisible();
		await inspector.getByTestId('inspector-diff-toggle').click();
		await expect(inspector.getByTestId('inspector-input')).toBeVisible();
	});

	test('a step that changed the message: the diff names the headers and lines', async ({ page, request }) => {
		const review = (await executions(request)).find((trace) => trace.flow === 'review')!;
		await openTrace(page, `/i/orders/f/review?mode=trace&trace=${encodeURIComponent(review.id)}`);
		await stepNode(page, 'approve').click();
		const inspector = page.getByTestId('inspector');
		await inspector.getByTestId('inspector-diff-toggle').click();
		await expect(inspector.locator('[data-testid="diff-header"][data-change="added"]')).toContainText('approved');
	});

	test('a cut body and a value left out are said in words', async ({ page, request }) => {
		const handled = (await executions(request)).find((trace) => trace.status === 'handled')!;
		await openTrace(page, `/i/orders/f/intake?mode=trace&trace=${encodeURIComponent(handled.id)}&step=make-order`);
		const output = page.getByTestId('output-message');
		await expect(output.getByTestId('message-notes')).toContainText('Incomplete: the history did not store X-Attachment');
		await expect(output.locator('[data-testid="header"][data-name="X-Attachment"]').getByTestId('header-incomplete')).toBeVisible();

		const all = await executions(request);
		let cutShown = false;
		for (const review of all.filter((trace) => trace.flow === 'review')) {
			await page.goto(`/i/orders/f/review?mode=trace&trace=${encodeURIComponent(review.id)}&step=approve`);
			const body = page.getByTestId('output-message');
			await expect(body).toBeVisible();
			if ((await body.getByTestId('body-cut').count()) > 0) {
				await expect(body.getByTestId('body-cut')).toContainText('Truncated. Cut: the first 2 KiB of 293 KiB are shown.');
				cutShown = true;
				break;
			}
		}
		expect(cutShown).toBe(true);
	});

	test('the live tail appends what ends and shows a gap; an instance that did not answer is said plainly', async ({ page, request }) => {
		await openTrace(page, '/i/orders?mode=trace');
		const before = await rows(page).count();
		await hook(request, 'integrations/orders/traces', { append: 1, status: 'failed' });
		await expect(rows(page)).toHaveCount(before + 2);
		await expect(rows(page).first()).toHaveAttribute('data-status', /failed|completed/);
		await hook(request, 'integrations/orders/traces', { gap: { reason: 'expired' } });
		await expect(panel(page).getByTestId('trace-gap')).toContainText('may be missing here: its history dropped some executions');

		await hook(request, 'integrations/pricing/traces', { slow: true });
		await openTrace(page, '/i/pricing?mode=trace');
		await expect(panel(page).getByTestId('trace-silent')).toContainText('Not every instance answered');
		await expect(panel(page).getByTestId('trace-silent-instance')).toContainText('did not answer within 5 seconds');
	});
});

test.describe('replay', () => {
	test('edit and replay: the dry run first, then the replay, then the new execution', async ({ page, request }) => {
		const id = await failedId(request);
		await openTrace(page, `/i/orders/f/fulfil?mode=trace&trace=${encodeURIComponent(id)}&step=ask-price`);
		const inspector = page.getByTestId('inspector');
		await expect(inspector.getByTestId('output-message')).toBeVisible();
		await inspector.getByTestId('edit-replay').click();
		const replay = inspector.getByTestId('replay-panel');

		// The masked header is offered empty, never as ***.
		const auth = replay.locator('[data-testid="replay-header"][data-name="Authorization"] input[data-field="value"]');
		await expect(auth).toHaveValue('');
		await replay.locator('[data-testid="replay-header"][data-name="amount"] input[data-field="value"]').fill('70');

		// No replay before a dry run.
		await expect(replay.getByTestId('replay-confirm')).toHaveCount(0);
		await replay.getByTestId('replay-dry-run').click();
		const plan = replay.getByTestId('replay-plan');
		await expect(plan.getByTestId('replay-entry')).toHaveText('It enters flow fulfil at step ask-price.');
		await expect(replay.getByTestId('replay-confirm')).not.toHaveAttribute('aria-disabled', 'true');

		// A correction after the dry run asks for a new one.
		await replay.locator('[data-testid="replay-header"][data-name="amount"] input[data-field="value"]').fill('71');
		await expect(plan.getByTestId('replay-stale')).toBeVisible();
		await expect(replay.getByTestId('replay-confirm')).toHaveAttribute('aria-disabled', 'true');
		await replay.getByTestId('replay-dry-run').click();
		await expect(plan.getByTestId('replay-stale')).toHaveCount(0);

		await replay.getByTestId('replay-confirm').click();
		const outcome = replay.getByTestId('replay-outcome');
		await expect(outcome).toContainText('Replayed: it completed');
		await expect(outcome).toBeFocused();
		await outcome.getByTestId('replay-open-new').click();
		await expect(page).toHaveURL(/trace=/);
		const current = panel(page).locator('[data-testid="trace-row"][aria-current="true"]');
		await expect(current).toHaveAttribute('data-status', 'completed');
		await expect(current).toContainText('replay');
		await expect(stepNode(page, 'done')).toHaveAttribute('data-lit', 'ok');
	});

	test('a plain replay runs the step again on its input; one that cannot be, or need not be, replayed says why and offers no replay', async ({ page, request }) => {
		const id = await failedId(request);
		await openTrace(page, `/i/orders/f/fulfil?mode=trace&trace=${encodeURIComponent(id)}&step=ask-price`);
		await page.getByTestId('replay').click();
		const replay = page.getByTestId('replay-panel');
		await expect(replay.getByTestId('replay-what')).toContainText('It runs step ask-price again on its input');
		await replay.getByTestId('replay-dry-run').click();
		await expect(replay.getByTestId('replay-warnings')).toContainText('may fail the same way');
		await expect(replay.getByTestId('replay-confirm')).toBeVisible();

		// The handled order's failed step replays from its whole input, which the history holds.
		const handled = (await executions(request)).find((trace) => trace.status === 'handled')!;
		await openTrace(page, `/i/orders/f/intake?mode=trace&trace=${encodeURIComponent(handled.id)}&step=make-order`);
		await page.getByTestId('replay').click();
		await page.getByTestId('replay-dry-run').click();
		await expect(page.getByTestId('replay-entry')).toHaveText('It enters flow intake at step make-order.');
		await page.getByTestId('replay-confirm').click();
		await expect(page.getByTestId('replay-outcome')).toContainText('Replayed: it completed');

		// The error route's step: its input is the failed state, with a value the history did not store.
		await openTrace(page, `/i/orders/f/intake?mode=trace&trace=${encodeURIComponent(handled.id)}&step=retry`);
		await page.getByTestId('replay').click();
		await page.getByTestId('replay-dry-run').click();
		await expect(page.getByTestId('replay-error')).toContainText('values the history did not store: X-Attachment');
		await expect(page.getByTestId('replay-not-offered')).toContainText('It cannot be replayed');
		await expect(page.getByTestId('replay-confirm')).toHaveCount(0);

		// An order whose last execution completed is not replayed again.
		const done = (await executions(request)).find((trace) => trace.flow === 'fulfil' && trace.status === 'completed' && !trace.replayed)!;
		await openTrace(page, `/i/orders/f/fulfil?mode=trace&trace=${encodeURIComponent(done.id)}&step=done`);
		await page.getByTestId('replay').click();
		await page.getByTestId('replay-dry-run').click();
		await expect(page.getByTestId('replay-skipped')).toContainText('its last execution completed');
		await expect(page.getByTestId('replay-not-offered')).toContainText('It is not replayed');
		await expect(page.getByTestId('replay-confirm')).toHaveCount(0);
	});

	test('the canvas keeps its zoom when the dock is toggled; it refits only when the inspector opens or closes', async ({ page, request }) => {
		await page.goto('/i/orders/f/intake');
		const canvas = await canvasReady(page, 'flow');
		const viewport = canvas.locator('.svelte-flow__viewport');
		await canvas.getByRole('button', { name: /zoom in/i }).click();
		await canvas.getByRole('button', { name: /zoom in/i }).click();
		await page.waitForTimeout(400);
		const zoomed = await viewport.getAttribute('style');
		await dock(page).getByTestId('dock-toggle').click();
		await page.waitForTimeout(600);
		expect(await viewport.getAttribute('style')).toBe(zoomed);
		await dock(page).getByTestId('dock-toggle').click();
		await page.waitForTimeout(600);
		expect(await viewport.getAttribute('style')).toBe(zoomed);

		const id = await failedId(request);
		await openTrace(page, `/i/orders/f/fulfil?mode=trace&trace=${encodeURIComponent(id)}`);
		const before = await page.locator('[data-testid="flow-canvas"] .svelte-flow__viewport').getAttribute('style');
		await stepNode(page, 'ask-price').click();
		await expect(page.getByTestId('inspector')).toBeVisible();
		await expect(stepNode(page, 'ask-price')).toBeInViewport();
		await expect.poll(() => page.locator('[data-testid="flow-canvas"] .svelte-flow__viewport').getAttribute('style')).not.toBe(before);
	});

	test('approve a replay the assistant proposed: its card shows the replay and the dry run', async ({ page }) => {
		await page.goto('/');
		await openDock(page);
		await ask(page, 'replay the failed order');
		const proposal = card(dock(page));
		await expect(proposal).toHaveAttribute('data-status', 'pending');
		await expect(proposal.getByTestId('card-title')).toContainText('Replay ORD-FAIL of orders from fulfil/ask-price');
		await expect(proposal.getByTestId('card-replay-set')).toContainText('amount');
		await expect(proposal.getByTestId('card-replay-set')).toContainText('70');
		await expect(proposal.getByTestId('card-dry-run-entry')).toContainText('It enters flow fulfil at step ask-price.');
		await proposal.getByTestId('approve').click();
		await expect(proposal).toHaveAttribute('data-status', 'executed');
		await expect(proposal.getByTestId('card-outcome')).toContainText('Replayed ORD-FAIL: it completed');
		await proposal.getByTestId('card-replay-trace').click();
		await expect(page).toHaveURL(/\/i\/orders\?mode=trace&trace=/);
		await expect(panel(page)).toBeVisible();
	});
});

test.describe('approving replays', () => {
	test('an approver without access to payloads may not approve a replay that sets headers, and is told why; reject stays', async ({ page, request }) => {
		await page.goto('/');
		await openDock(page);
		await ask(page, 'replay the failed order');
		await expect(card(dock(page))).toHaveAttribute('data-status', 'pending');

		await hook(request, 'auth', { mode: 'oidc', signInAs: { id: 'abe', name: 'Abe', roles: ['approver'] } });
		await page.context().clearCookies();
		await page.goto('/');
		await page.getByTestId('sign-in').click();
		await expect(page.getByTestId('user-name').first()).toHaveText('Abe');
		await page.getByTestId('approvals').click();
		const proposal = card(page.getByTestId('approvals-panel'));
		await expect(proposal).toHaveAttribute('data-status', 'pending');
		// The values it sets come from a payload: hidden from Abe, the names shown.
		await expect(proposal.getByTestId('card-replay-set')).toContainText('amount');
		await expect(proposal.getByTestId('card-replay-hidden')).toBeVisible();
		await expect(proposal.getByTestId('approve')).toHaveCount(0);
		await expect(proposal.getByTestId('approve-why')).toContainText('Approving a replay that sets or removes headers needs access to payloads');
		await expect(proposal.getByTestId('reject')).toBeVisible();
	});

	test('a replay planned again at approval that differs from its dry run ends stale, and the card says so', async ({ page, request }) => {
		await page.goto('/');
		await openDock(page);
		await ask(page, 'replay the failed order');
		const proposal = card(dock(page));
		await hook(request, 'changes/replan-next');
		await proposal.getByTestId('approve').click();
		await expect(proposal).toHaveAttribute('data-status', 'stale');
		await expect(proposal.getByTestId('card-outcome')).toContainText('planned again at approval');
	});

	test('a live list that fell behind shows a gap in words', async ({ page, request }) => {
		await openTrace(page, '/i/orders?mode=trace');
		await hook(request, 'integrations/orders/traces', { gap: { reason: 'behind' } });
		await expect(panel(page).locator('[data-testid="trace-gap"][data-reason="behind"]')).toContainText(
			'it records faster than the live list can follow, so the list skipped ahead'
		);
	});

	test('an instance the Factory cannot ask shows why, in its words', async ({ page, request }) => {
		const id = await failedId(request);
		await openTrace(page, `/i/orders/f/fulfil?mode=trace&trace=${encodeURIComponent(id)}`);
		await hook(request, 'integrations/orders/traces', { unavailable: 1 });
		await stepNode(page, 'ask-price').click();
		const note = page.getByTestId('inspector-state-note');
		await expect(note).toHaveAttribute('data-kind', 'instance-unavailable');
		await expect(note).toContainText('It did not accept the connection.');
	});
});

test.describe('states, not errors', () => {
	test('an expired execution and a gone instance are states; a search that times out can be tried again', async ({ page, request }) => {
		const all = await executions(request);
		const id = await failedId(request);
		await openTrace(page, '/i/orders?mode=trace');

		await hook(request, 'integrations/orders/traces', { expire: id });
		await page.goto(`/i/orders?mode=trace&trace=${encodeURIComponent(id)}`);
		const state = panel(page).getByTestId('trace-selected-state');
		await expect(state).toHaveAttribute('data-kind', 'expired');
		await expect(state).toContainText("history no longer holds this execution");
		await expect(state.getByTestId('trace-selected-state-retry')).toHaveCount(0);

		const other = all.find((trace) => trace.id !== id && trace.flow === 'intake')!;
		await hook(request, 'integrations/orders/traces', { timeout: 1 });
		await page.goto(`/i/orders?mode=trace&trace=${encodeURIComponent(other.id)}`);
		await expect(state).toHaveAttribute('data-kind', 'searching');
		await expect(state).toContainText('Still searching');
		await state.getByTestId('trace-selected-state-retry').click();
		await expect(state).toHaveCount(0);
		await expect(flowNode(page, 'intake')).toHaveAttribute('data-lit', /ok|failed/);

		await hook(request, 'integrations/orders/traces', { gone: true });
		await page.goto(`/i/orders?mode=trace&trace=${encodeURIComponent(other.id)}`);
		await expect(state).toHaveAttribute('data-kind', 'instance-gone');
		await expect(state).toContainText('Instance gone');
		await expect(panel(page).getByTestId('trace-empty')).toBeVisible();
	});

	test('a message whose instance is unavailable is a state with a retry', async ({ page, request }) => {
		const id = await failedId(request);
		await hook(request, 'integrations/orders/traces', { unavailable: 1 });
		await page.goto(`/i/orders/f/fulfil?mode=trace&trace=${encodeURIComponent(id)}&step=ask-price`);
		const note = page.getByTestId('inspector-state-note');
		// The execution read may take the one failure, or the message read does.
		if (await note.isVisible().catch(() => false)) {
			await expect(note).toHaveAttribute('data-kind', 'instance-unavailable');
			await note.getByTestId('inspector-state-note-retry').click();
		} else {
			const selected = panel(page).getByTestId('trace-selected-state');
			await expect(selected).toHaveAttribute('data-kind', 'instance-unavailable');
			await selected.getByTestId('trace-selected-state-retry').click();
		}
		await expect(page.getByTestId('output-message')).toBeVisible();
	});
});

test.describe('access to payloads', () => {
	test('a user without it sees the path and the errors, but no payload, and why', async ({ page, request }) => {
		const id = await failedId(request);
		await hook(request, 'auth', { mode: 'oidc', signInAs: { id: 'oli', name: 'Oli', roles: ['operator'] } });
		await page.context().clearCookies();
		await page.goto(`/i/orders/f/fulfil?mode=trace&trace=${encodeURIComponent(id)}&step=ask-price`);
		await page.getByTestId('sign-in').click();
		await expect(page.getByTestId('user-name').first()).toHaveText('Oli');
		await canvasReady(page, 'flow');

		await expect(stepNode(page, 'ask-price')).toHaveAttribute('data-lit', 'failed');
		const inspector = page.getByTestId('inspector');
		await expect(inspector.getByTestId('inspector-error')).toContainText('is not a number');
		await expect(inspector.getByTestId('inspector-no-access')).toContainText('needs access to payloads, which you do not have');
		await expect(inspector.getByTestId('input-message')).toHaveCount(0);
		await expect(inspector.getByTestId('share-input')).toHaveCount(0);
		await expect(inspector.getByTestId('edit-replay')).toHaveCount(0);
		await expect(inspector.getByTestId('inspector-why')).toContainText('Edit and replay needs access to payloads');
		// A replay as it was needs the role only.
		await expect(inspector.getByTestId('replay')).toBeVisible();
	});

	test('a viewer is offered no replay, no sandbox, no share, and is told why', async ({ page, request }) => {
		const id = await failedId(request);
		await hook(request, 'auth', { mode: 'oidc', signInAs: { id: 'vi', name: 'Vi', roles: ['viewer'], payloads: true } });
		await page.context().clearCookies();
		await page.goto(`/i/orders/f/fulfil?mode=trace&trace=${encodeURIComponent(id)}&step=ask-price`);
		await page.getByTestId('sign-in').click();
		const inspector = page.getByTestId('inspector');
		await expect(inspector.getByTestId('input-message')).toBeVisible();
		await expect(inspector.getByTestId('inspector-actions').getByRole('button')).toHaveCount(0);
		await expect(inspector.getByTestId('inspector-why')).toContainText('Replaying needs the role operator; your highest role is viewer.');
		await expect(inspector.getByTestId('share-why')).toContainText('needs the role operator');
	});
});

test.describe('the sandbox, sharing and tracing', () => {
	test('run in sandbox, prefilled from the opened input, labelled as a sandbox run; a flow that reaches out says what it needs', async ({ page, request }) => {
		const intake = (await executions(request)).find((trace) => trace.flow === 'intake' && trace.status === 'completed')!;
		await openTrace(page, `/i/orders/f/intake?mode=trace&trace=${encodeURIComponent(intake.id)}&step=make-order`);
		await expect(page.getByTestId('input-message')).toBeVisible();
		await page.getByTestId('run-sandbox').click();
		const dialog = page.getByTestId('sandbox-dialog');
		await expect(dialog).toBeVisible();
		await expect(dialog.getByTestId('sandbox-label')).toHaveText('Sandbox, not production');
		await expect(dialog.getByTestId('sandbox-prefilled')).toContainText('Authorization: masked');
		await expect(dialog.getByTestId('sandbox-headers')).toHaveValue(/amount: /);
		await expect(dialog.getByTestId('sandbox-headers')).not.toHaveValue(/\*\*\*/);
		await dialog.getByTestId('sandbox-body').fill('73');
		await dialog.getByTestId('sandbox-run').click();
		const result = dialog.getByTestId('sandbox-result');
		await expect(result).toHaveAttribute('data-status', 'ok');
		await expect(result).toContainText('Not production');
		await expect(result.getByTestId('sandbox-step')).toHaveCount(4);
		await expect(result.locator('[data-testid="sandbox-step"][data-step="amount"]')).toContainText('set amount');

		await dialog.getByTestId('sandbox-flow').selectOption('fulfil');
		await dialog.getByTestId('sandbox-run').click();
		const problem = dialog.getByTestId('sandbox-problem');
		await expect(problem).toHaveAttribute('data-code', 'not-hermetic');
		await expect(problem.getByTestId('sandbox-capabilities')).toContainText('/var/log/orders.log');
		await dialog.getByTestId('sandbox-close').click();
		await expect(dialog).toBeHidden();
	});

	test('share an input with the assistant and see it in the dock, as shared data', async ({ page, request }) => {
		const id = await failedId(request);
		await openTrace(page, `/i/orders/f/fulfil?mode=trace&trace=${encodeURIComponent(id)}&step=ask-price`);
		await page.getByTestId('share-input').click();
		await expect(page.getByTestId('share-status')).toContainText('Shared the input with the assistant');
		const shared = dock(page).locator('[data-role="share"]');
		await expect(shared).toHaveCount(1);
		const view = shared.getByTestId('share-view');
		await expect(view.getByTestId('share-text')).toHaveText('Shared the input of orders/fulfil/ask-price');
		await expect(view.getByTestId('share-where')).toHaveAttribute('data-side', 'parent');
		await expect(view.getByTestId('share-message')).toBeHidden();
		await view.locator('summary').click();
		await expect(view.getByTestId('share-message').getByTestId('header-masked')).toBeVisible();
		await ask(page, 'what did I share');
		await expect(dock(page).locator('[data-role="assistant"]').last()).toContainText('Shared the input of orders/fulfil/ask-price');
	});

	test('change the trace profile, warned that it restarts the runtimes; per instance its history', async ({ page }) => {
		await page.goto('/i/orders');
		await canvasReady(page, 'integration');
		const tracing = sidebar(page).getByTestId('tracing');
		await expect(tracing.getByTestId('tracing-instance')).toHaveCount(1);
		await expect(tracing.getByTestId('tracing-instance')).toContainText(/Its history goes back \d+ minutes\. It holds .* of at most 512 MiB\./);
		await expect(tracing.getByTestId('tracing-warning')).toHaveCount(0);
		await tracing.getByTestId('tracing-profile').selectOption('off');
		await expect(tracing.getByTestId('tracing-warning')).toContainText('restarts every runtime');
		await tracing.getByTestId('tracing-save').click();
		await expect(tracing.getByTestId('tracing-done')).toHaveText('Profile set: the runtimes restart with it.');
		await expect(tracing.getByTestId('tracing-warning')).toHaveCount(0);

		await page.getByTestId('mode-trace').click();
		await expect(panel(page).getByTestId('trace-empty')).toContainText('its trace profile is off');
		// The profile explains the instance without a history: it is not "did not answer".
		await expect(panel(page).getByTestId('trace-profile-note')).toContainText('Tracing is off');
		await expect(panel(page).getByTestId('trace-silent')).toHaveCount(0);
	});
});

test.describe('the keyboard', () => {
	test('the list, the inspector and the forms', async ({ page }) => {
		await openTrace(page, '/i/orders/f/fulfil?mode=trace');

		// The filter: choose with the keyboard, apply with Enter.
		await panel(page).getByTestId('filter-message').focus();
		await page.keyboard.type('ORD-FAIL');
		await page.keyboard.press('Enter');
		await expect(rows(page)).toHaveCount(2);

		// The list: arrows move, Enter selects.
		await rows(page).first().focus();
		await page.keyboard.press('ArrowDown');
		await expect(rows(page).nth(1)).toBeFocused();
		await page.keyboard.press('ArrowUp');
		await expect(rows(page).first()).toBeFocused();
		await page.keyboard.press('End');
		await expect(rows(page).nth(1)).toBeFocused();
		const failed = rows(page).filter({ has: page.locator('[data-status="failed"]') }).first();
		await failed.focus();
		await page.keyboard.press('Enter');
		await expect(failed).toHaveAttribute('aria-current', 'true');
		await expect(failed).toBeFocused();

		// A step of the canvas opens with the keyboard, and so does everything in the inspector.
		await stepNode(page, 'ask-price').locator('xpath=..').focus();
		await page.keyboard.press('Enter');
		const inspector = page.getByTestId('inspector');
		await expect(inspector.getByTestId('output-message')).toBeVisible();
		await inspector.getByTestId('inspector-diff-toggle').focus();
		await page.keyboard.press('Enter');
		await expect(inspector.getByTestId('message-diff')).toBeVisible();
		await page.keyboard.press('Space');
		await expect(inspector.getByTestId('inspector-input')).toBeVisible();

		await inspector.getByTestId('edit-replay').focus();
		await page.keyboard.press('Enter');
		const amount = inspector.locator('[data-testid="replay-header"][data-name="amount"] input[data-field="value"]');
		await amount.focus();
		await page.keyboard.press('Control+a');
		await page.keyboard.type('70');
		// Enter in a field makes the dry run, which takes the focus.
		await page.keyboard.press('Enter');
		await expect(inspector.getByTestId('replay-plan')).toBeFocused();
		await inspector.getByTestId('replay-confirm').focus();
		await page.keyboard.press('Enter');
		await expect(inspector.getByTestId('replay-outcome')).toBeFocused();

		// The sandbox form: open, fill, run, close with Escape.
		await inspector.getByTestId('run-sandbox').focus();
		await page.keyboard.press('Enter');
		const dialog = page.getByTestId('sandbox-dialog');
		await expect(dialog.getByTestId('sandbox-flow')).toBeFocused();
		await dialog.getByTestId('sandbox-flow').selectOption('intake');
		await dialog.getByTestId('sandbox-body').focus();
		await page.keyboard.type('12');
		await dialog.getByTestId('sandbox-run').focus();
		await page.keyboard.press('Enter');
		await expect(dialog.getByTestId('sandbox-result')).toHaveAttribute('data-status', 'ok');
		await page.keyboard.press('Escape');
		await expect(dialog).toBeHidden();
	});
});
