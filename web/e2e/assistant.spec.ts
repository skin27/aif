// The assistant against the mock's scripted one: turns that filter the tiles
// and open a flow, change requests approved, rejected and stale, the header
// indicator across two pages, an assistant that is not available, a stream
// that drops, the keyboard, and hostile Markdown. These use the hooks of the
// mock and are skipped against a real Factory.

import { expect, test, type APIRequestContext } from '@playwright/test';
import process from 'node:process';
import { ask, card, dock, messageBox, openDock } from './assistant.ts';
import { openFleet, tile } from './tiles.ts';

test.skip(Boolean(process.env.AIF_BASE_URL), 'needs the hooks of the mock');

async function hook(request: APIRequestContext, path: string, data: object = {}) {
	const response = await request.post(`/__mock/${path}`, { data });
	expect(response.ok(), `/__mock/${path}`).toBe(true);
}

test.beforeEach(async ({ request }) => {
	await hook(request, 'reset');
});

test.describe('turns', () => {
	test('"what is failing" filters the tiles through the filter, and answers', async ({ page }) => {
		await openFleet(page);
		await openDock(page);
		await ask(page, 'what is failing');

		// Filtered as a user would: the chip, the URL, the grid.
		await expect(page.getByTestId('tile')).toHaveCount(1);
		await expect(tile(page, 'edi-inbound')).toBeVisible();
		await expect(page).toHaveURL(/state=failed/);
		await expect(page.locator('[data-state-filter="failed"]')).toHaveAttribute('aria-pressed', 'true');

		const answer = dock(page).locator('[data-role="assistant"]').last();
		await expect(answer.getByTestId('markdown')).toContainText('EDI inbound');
		await expect(answer.getByTestId('markdown').locator('strong').first()).toHaveText('EDI inbound');
		// Each tool call a chip: its tier in a word, its summary, done.
		const chips = answer.getByTestId('tool-chip');
		await expect(chips).toHaveCount(2);
		await expect(chips.nth(0)).toHaveAttribute('data-status', 'done');
		await expect(chips.nth(0)).toContainText('Read');
		await expect(chips.nth(0)).toContainText('Listed 6 integrations: 1 failed, 1 degraded');
		await expect(chips.nth(1)).toContainText('View');
		// The finished answer is announced once, politely.
		await expect(page.getByTestId('announcement')).toContainText('The assistant answered: One integration is failing');
		await expect(page.getByTestId('announcement')).toHaveAttribute('aria-live', 'polite');
	});

	test('"open orders intake" opens that flow; the conversation stays in the dock', async ({ page }) => {
		await openFleet(page);
		await openDock(page);
		await ask(page, 'open orders intake');

		await expect(page).toHaveURL(/\/i\/orders\/f\/intake$/);
		await expect(page.getByTestId('crumb-flow')).toContainText('intake');
		await expect(dock(page).locator('[data-role="user"]')).toHaveText(['You: open orders intake']);
		await expect(dock(page).locator('[data-role="assistant"]')).toContainText('I opened the flow intake');

		// The context of the next message is the canvas.
		const sent = page.waitForRequest((request) => request.url().endsWith('/messages'));
		await ask(page, 'hello');
		expect((await sent).postDataJSON()).toEqual({
			text: 'hello',
			context: { route: '/i/orders/f/intake', integration: 'orders', flow: 'intake' }
		});
	});

	test('a turn that ends in an error says so plainly, with its failed tool call', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'fail');

		const answer = dock(page).locator('[data-role="assistant"]').last();
		await expect(answer.getByTestId('tool-chip')).toHaveAttribute('data-status', 'failed');
		await expect(answer.getByTestId('tool-chip')).toContainText('the store did not answer within 5 s');
		await expect(answer.getByTestId('stop-reason')).toContainText("The turn failed. The model's API answered 500");
	});

	test('a dropped stream is recovered from the stored conversation', async ({ page, request }) => {
		await openFleet(page);
		await hook(request, 'chat/drop-next', { after: 4 });
		await ask(page, 'what is failing');

		await expect(dock(page).getByTestId('interrupted')).toContainText('The stream was interrupted. This is what the Factory stored.');
		const answer = dock(page).locator('[data-role="assistant"]').last();
		await expect(answer).toContainText('I filtered the tiles to show only those.');
		await expect(answer.getByTestId('tool-chip')).toHaveCount(2);
	});

	test('conversations: a new one, an earlier one picked, one deleted after a question', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'first conversation');
		await dock(page).getByTestId('new-conversation').click();
		await expect(dock(page).getByTestId('message')).toHaveCount(0);
		await ask(page, 'second conversation');

		await dock(page).getByTestId('conversations-toggle').click();
		const items = dock(page).getByTestId('conversation');
		await expect(items.locator('.title')).toHaveText(['second conversation', 'first conversation']);
		await items.nth(1).click();
		await expect(dock(page).locator('[data-role="user"]')).toHaveText(['You: first conversation']);

		await dock(page).getByTestId('delete-conversation').click();
		const confirm = page.getByTestId('confirm-delete-conversation');
		await expect(confirm).toContainText('first conversation');
		await confirm.getByTestId('confirm').click();
		await expect(dock(page).getByTestId('message')).toHaveCount(0);
		await dock(page).getByTestId('conversations-toggle').click();
		await expect(dock(page).getByTestId('conversation').locator('.title')).toHaveText(['second conversation']);
	});
});

test.describe('approval cards', () => {
	test('"deploy orders v2": the card with the diff, the failed test and the new capability; approved, the note and v2', async ({ page, request }) => {
		await hook(request, 'integrations/orders/version', { message: 'slower' });
		await openFleet(page);
		await ask(page, 'deploy orders v2');

		const proposal = card(dock(page));
		await expect(proposal).toHaveAttribute('data-status', 'pending');
		await expect(proposal.getByTestId('card-title')).toHaveText('Deploy orders v2 (replaces v1)');
		await expect(proposal.getByTestId('card-status')).toHaveText('Waiting for approval');
		await expect(proposal.getByTestId('card-rationale')).toContainText('I did not deploy anything');
		await expect(proposal).toContainText("The assistant's words");
		await expect(proposal.getByTestId('card-state')).toContainText('Running');
		await expect(proposal.getByTestId('card-versions')).toContainText('v1');
		await expect(proposal.getByTestId('card-versions')).toContainText('v2');

		// The diff is folded until asked for.
		const diff = proposal.getByTestId('card-diff');
		await expect(diff.getByTestId('diff-lines')).toBeHidden();
		await diff.locator('summary').click();
		await expect(diff.locator('[data-testid="diff-line"][data-op="add"]')).toHaveCount(1);
		await expect(diff.locator('[data-testid="diff-line"][data-op="remove"]')).toHaveCount(1);

		await expect(proposal.getByTestId('card-validation')).toContainText('Valid');
		await expect(proposal.getByTestId('card-validation')).toContainText('deprecated');
		await expect(proposal.getByTestId('card-test-counts')).toHaveText('2 passed, 1 failed, of 3');
		await expect(proposal.getByTestId('card-test-failure')).toHaveCount(1);
		await expect(proposal.getByTestId('card-test-failure')).toContainText('price rounds to cents');
		await expect(proposal.getByTestId('card-test-failure')).toContainText('expected body.total to be "42.00", got "42"');

		// The new capability is marked with a word.
		const capabilities = proposal.getByTestId('card-capability');
		await expect(capabilities).toHaveCount(2);
		const added = proposal.locator('[data-testid="card-capability"][data-new]');
		await expect(added).toHaveCount(1);
		await expect(added).toContainText('new');
		await expect(added).toContainText('api.example.com:443');
		await expect(capabilities.filter({ hasText: '/var/log/orders.log' })).not.toContainText('new');

		await expect(page.getByTestId('approvals-count')).toHaveText('1');

		await proposal.getByTestId('approve').click();
		await expect(proposal).toHaveAttribute('data-status', 'executed');
		await expect(proposal.getByTestId('card-outcome')).toContainText('Deployed v2 of Orders intake.');
		// The focus goes to what came of it, not to the page.
		await expect(proposal.getByTestId('card-outcome')).toBeFocused();
		await expect(dock(page).locator('[data-role="note"]')).toContainText('Approved and executed: Deploy orders v2');
		await expect(dock(page).locator('[data-role="note"]')).toContainText('Factory');
		await expect(tile(page, 'orders').getByTestId('deployed-version')).toHaveText('v2');
		await expect(page.getByTestId('approvals-count')).toHaveText('0');
	});

	test('"stop ticker" rejected with a reason: nothing changes, the assistant is told', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'stop ticker');

		const proposal = card(dock(page));
		await expect(proposal.getByTestId('card-title')).toHaveText('Stop Ticker');
		await expect(proposal.getByTestId('card-target')).toHaveText('Stopped');
		await proposal.getByTestId('reject').click();
		await expect(proposal.getByTestId('reject-reason')).toBeFocused();
		await expect(proposal.getByTestId('reject-reason')).toHaveAttribute('maxlength', '500');
		await proposal.getByTestId('reject-reason').fill('Not during the demo');
		await proposal.getByTestId('confirm-reject').click();

		await expect(proposal).toHaveAttribute('data-status', 'rejected');
		await expect(proposal.getByTestId('card-outcome')).toContainText('Rejected');
		await expect(proposal.getByTestId('card-outcome')).toBeFocused();
		await expect(proposal.getByTestId('reject-reason')).toHaveCount(0);
		await expect(dock(page).locator('[data-role="note"]')).toContainText('Reason: Not during the demo');
		await expect(tile(page, 'ticker')).toHaveAttribute('data-state', 'running');
	});

	test('a stale approval is refused with its reason, and the card shows it stale', async ({ page, request }) => {
		await openFleet(page);
		await ask(page, 'stop ticker');
		await hook(request, 'changes/stale-next');

		const proposal = card(dock(page));
		await proposal.getByTestId('approve').click();
		await expect(proposal.getByTestId('card-problem')).toContainText('Not approved: The change request is stale');
		await expect(proposal.getByTestId('card-problem')).toContainText('changed since it was proposed');
		await expect(proposal).toHaveAttribute('data-status', 'stale');
		await expect(proposal.getByTestId('card-status')).toHaveText('Stale');
		await expect(proposal.getByTestId('approve')).toHaveCount(0);
		await expect(tile(page, 'ticker')).toHaveAttribute('data-state', 'running');
	});

	test('the header counts what waits, on load and live; an approval in a second page updates the first', async ({ page, context }) => {
		await openFleet(page);
		await expect(page.getByTestId('approvals-count')).toHaveText('0');
		await ask(page, 'stop ticker');
		await expect(page.getByTestId('approvals-count')).toHaveText('1');

		// A page opened now reads it on load.
		const second = await context.newPage();
		await openFleet(second);
		await expect(second.getByTestId('approvals-count')).toHaveText('1');

		// A second proposal reaches the other page live.
		await ask(page, 'stop ticker');
		await expect(second.getByTestId('approvals-count')).toHaveText('2');

		await second.getByTestId('approvals').click();
		const panel = second.getByTestId('approvals-panel');
		await expect(panel).toBeVisible();
		await expect(card(panel)).toHaveCount(2);
		// The newest first: approved, it stops ticker, and moves to the decided ones.
		await card(panel).first().getByTestId('approve').click();
		await expect(panel.locator('[data-testid="approval-card"][data-status="executed"]')).toHaveCount(1);
		await expect(panel.locator('[data-testid="approval-card"][data-status="pending"]')).toHaveCount(1);
		await expect(second.getByTestId('approvals-count')).toHaveText('1');

		// In the first page: decided too, without a reload.
		await expect(page.getByTestId('approvals-count')).toHaveText('1');
		await expect(dock(page).locator('[data-testid="approval-card"][data-status="executed"]')).toHaveCount(1);
		await expect(dock(page).locator('[data-testid="approval-card"][data-status="pending"]')).toHaveCount(1);
		await second.close();
	});
});

test.describe('the assistant not available', () => {
	test('the dock says why, and nothing pretends otherwise', async ({ page, request }) => {
		await hook(request, 'assistant', { available: false, reason: 'The Factory has no credentials. Start it with ANTHROPIC_API_KEY set.' });
		await openFleet(page);

		const unavailable = dock(page).getByTestId('assistant-unavailable');
		await expect(unavailable).toContainText('The assistant is not available.');
		await expect(unavailable).toContainText('Start it with ANTHROPIC_API_KEY set.');
		await expect(messageBox(page)).toHaveCount(0);
		await expect(dock(page).getByRole('button', { name: 'Send' })).toHaveCount(0);
	});

	test('a message refused with 503 says so and goes back into the box', async ({ page, request }) => {
		await openFleet(page);
		await hook(request, 'assistant', { available: false, reason: 'Gone for a moment.' });
		await messageBox(page).fill('hello');
		await messageBox(page).press('Enter');

		await expect(dock(page).getByTestId('send-problem')).toHaveAttribute('data-kind', 'unavailable');
		await expect(dock(page).getByTestId('send-problem')).toContainText('The assistant cannot answer now');
		// The status is asked again: the dock then says it is not available.
		await expect(dock(page).getByTestId('assistant-unavailable')).toContainText('Gone for a moment.');
	});
});

test.describe('the keyboard', () => {
	test('Enter sends, Shift+Enter is a new line; the box is disabled during the turn and has the focus after it', async ({ page }) => {
		await openFleet(page);
		const box = messageBox(page);
		await box.focus();
		await page.keyboard.type('hello');
		await page.keyboard.press('Shift+Enter');
		await page.keyboard.type('there');
		await expect(box).toHaveValue('hello\nthere');

		await page.keyboard.press('Enter');
		await expect(box).toBeDisabled();
		await expect(dock(page).locator('[data-role="user"]')).toHaveText([/You:\s+hello\s+there/]);
		await expect(box).toBeEnabled();
		await expect(box).toBeFocused();
		await expect(box).toHaveValue('');
	});

	test('a card is decided from the keyboard; Escape leaves the reason', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'stop ticker');
		const proposal = card(dock(page));

		await proposal.getByTestId('reject').focus();
		await page.keyboard.press('Enter');
		await expect(proposal.getByTestId('reject-reason')).toBeFocused();
		await page.keyboard.press('Escape');
		await expect(proposal.getByTestId('reject')).toBeFocused();

		await page.keyboard.press('Tab');
		await expect(proposal.getByTestId('approve')).toBeFocused();
		await page.keyboard.press('Enter');
		await expect(proposal).toHaveAttribute('data-status', 'executed');
	});

	test('the indicator opens its panel from the keyboard, and Escape gives the focus back', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'stop ticker');
		const indicator = page.getByTestId('approvals');
		await expect(indicator).toHaveAccessibleName('Waiting for approval: 1 change request');

		await indicator.focus();
		await page.keyboard.press('Enter');
		const panel = page.getByTestId('approvals-panel');
		await expect(panel).toBeVisible();
		await expect(panel.getByRole('heading', { name: 'Waiting for approval' })).toBeVisible();
		// The focus is in the panel: Tab reaches the card's buttons.
		for (let presses = 0; presses < 8; presses++) {
			if (await card(panel).getByTestId('approve').evaluate((element) => element === document.activeElement)) break;
			await page.keyboard.press('Tab');
		}
		await expect(card(panel).getByTestId('approve')).toBeFocused();

		await page.keyboard.press('Escape');
		await expect(panel).toBeHidden();
		await expect(indicator).toBeFocused();
	});
});

test.describe('the user stays where they went', () => {
	test('a directive that comes after the user went elsewhere does not pull them back: it is offered', async ({ page }) => {
		await openFleet(page);
		await messageBox(page).fill('open orders intake slowly');
		await messageBox(page).press('Enter');
		await tile(page, 'pricing').getByRole('link').first().click();
		await expect(page).toHaveURL(/\/i\/pricing$/);

		const offer = dock(page).getByTestId('directive-offer');
		await expect(offer).toHaveText('Open the flow intake of Orders intake');
		await expect(dock(page).locator('[data-streaming]')).toHaveCount(0);
		await expect(page).toHaveURL(/\/i\/pricing$/);

		await offer.click();
		await expect(page).toHaveURL(/\/i\/orders\/f\/intake$/);
	});

	test('a directive does not close an open dialog: the approvals panel stays, the directive is offered', async ({ page }) => {
		await openFleet(page);
		await messageBox(page).fill('open orders intake slowly');
		await messageBox(page).press('Enter');
		await page.getByTestId('approvals').click();
		const panel = page.getByTestId('approvals-panel');
		await expect(panel).toBeVisible();

		await expect(dock(page).getByTestId('directive-offer')).toHaveCount(1, { timeout: 15_000 });
		await expect(panel).toBeVisible();
		await expect(page).toHaveURL(/\/$/);
		await page.keyboard.press('Escape');
		await expect(panel).toBeHidden();
	});

	test('no question is asked on the user\'s behalf: unsaved source holds a directive; refused, nothing is written', async ({ page }) => {
		const dialogs: string[] = [];
		page.on('dialog', (dialog) => {
			dialogs.push(dialog.message());
			void dialog.dismiss();
		});
		await openFleet(page, '/i/orders');
		const source = page.getByTestId('source-text');
		await source.fill(`${await source.inputValue()}\n# a note of mine`);

		await ask(page, 'what is failing');
		expect(dialogs).toEqual([]);
		await expect(page).toHaveURL(/\/i\/orders$/);
		const offer = dock(page).getByTestId('directive-offer');
		await expect(offer).toHaveText('Show failed integrations');

		// Clicked, the user is asked by the page; they choose to stay: nothing is written into the canvas URL.
		await offer.click();
		await expect.poll(() => dialogs.length).toBe(1);
		await page.waitForTimeout(400);
		await expect(page).toHaveURL(/\/i\/orders$/);
		expect(new URL(page.url()).search).toBe('');
		await expect(source).toHaveValue(/# a note of mine$/);
	});

	test('the end of a turn does not take the focus from where the user went', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'stop ticker');
		await messageBox(page).fill('hello slowly');
		await messageBox(page).press('Enter');
		await expect(messageBox(page)).toBeDisabled();

		const proposal = card(dock(page));
		await proposal.getByTestId('reject').click();
		const reason = proposal.getByTestId('reject-reason');
		await expect(reason).toBeFocused();
		await expect(messageBox(page)).toBeEnabled({ timeout: 15_000 });
		await page.keyboard.type('typed after the turn');
		await expect(reason).toBeFocused();
		await expect(reason).toHaveValue('typed after the turn');
		await expect(messageBox(page)).toHaveValue('');
	});

	test('a finished answer is announced while the dock is closed', async ({ page }) => {
		await openFleet(page);
		await messageBox(page).fill('hello slowly');
		await messageBox(page).press('Enter');
		await dock(page).getByTestId('dock-toggle').click();
		await expect(dock(page).getByTestId('dock-toggle')).toHaveAttribute('aria-expanded', 'false');

		const announcement = page.getByTestId('announcement');
		await expect(announcement).toContainText('The assistant answered: I am the mock assistant', { timeout: 15_000 });
		expect(await announcement.evaluate((element) => element.closest('[hidden]') === null)).toBe(true);
	});

	test('after a dropped stream nothing can be sent while the turn runs on; chat.updated says when it ended', async ({ page, request }) => {
		await openFleet(page);
		await hook(request, 'chat/drop-next', { after: 3, linger: 2500 });
		await messageBox(page).fill('what is failing');
		await messageBox(page).press('Enter');

		await expect(dock(page).getByTestId('interrupted')).toBeVisible();
		await expect(messageBox(page)).toBeDisabled();
		await expect(dock(page).getByTestId('turn-elsewhere')).toBeVisible();

		await expect(messageBox(page)).toBeEnabled({ timeout: 15_000 });
		await expect(dock(page).locator('[data-role="assistant"]').last()).toContainText('I filtered the tiles to show only those.');
		await expect(dock(page).getByTestId('send-problem')).toHaveCount(0);
		await ask(page, 'hello');
		await expect(dock(page).getByTestId('send-problem')).toHaveCount(0);
	});
});

test.describe('the card, from every side', () => {
	test('a card in the panel of another page reads its diff when it is opened; ids are never doubled', async ({ page, context, request }) => {
		await hook(request, 'integrations/orders/version', {});
		await openFleet(page);
		await ask(page, 'deploy orders v2');

		const second = await context.newPage();
		await openFleet(second);
		await second.getByTestId('approvals').click();
		const panelCard = card(second.getByTestId('approvals-panel'));
		const diff = panelCard.getByTestId('card-diff');
		await expect(diff.locator('summary')).toHaveText('Diff');
		const read = second.waitForRequest((call) => /\/api\/changes\/[^/?]+$/.test(new URL(call.url()).pathname));
		await diff.locator('summary').click();
		await read;
		await expect(diff.locator('[data-testid="diff-line"][data-op="add"]')).toHaveCount(1);
		await expect(diff.locator('summary')).toContainText('+1 −1');
		await second.close();

		// The same change in the chat and in the panel of one page: every id once.
		await page.getByTestId('approvals').click();
		const doubled = await page.evaluate(() => {
			const ids = [...document.querySelectorAll('[id]')].map((element) => element.id);
			return ids.filter((id, index) => ids.indexOf(id) !== index);
		});
		expect(doubled).toEqual([]);
	});

	test('a deploy without validation or tests says so', async ({ page, request }) => {
		await hook(request, 'integrations/orders/version', {});
		await openFleet(page);
		await ask(page, 'deploy orders v2 without reports');

		const proposal = card(dock(page));
		await expect(proposal.getByTestId('card-validation')).toContainText('No validation was run.');
		await expect(proposal.getByTestId('card-tests')).toContainText('No test report.');
	});

	test('a start shows the deployed version, its validation and capabilities', async ({ page, request }) => {
		await hook(request, 'integrations/ticker/state', { state: 'stopped' });
		await openFleet(page);
		await ask(page, 'start ticker');

		const proposal = card(dock(page));
		await expect(proposal.getByTestId('card-target')).toHaveText('Running');
		await expect(proposal.getByTestId('card-versions')).toHaveText('v1, deployed');
		await expect(proposal.getByTestId('card-validation')).toContainText('Valid');
		await expect(proposal.getByTestId('card-capability')).toContainText('/var/log/ticker.log');
		await expect(proposal.getByTestId('card-diff')).toHaveCount(0);
		await expect(proposal.getByTestId('card-tests')).toHaveCount(0);
	});

	test('the header says it does not know the count until the list was read, and why when it cannot be', async ({ page }) => {
		const pendingList = (url: URL) => url.pathname === '/api/changes' && url.searchParams.get('status') === 'pending';
		await page.route(pendingList, (route) =>
			route.fulfill({
				status: 503,
				contentType: 'application/problem+json',
				body: JSON.stringify({ title: 'Service Unavailable', status: 503, detail: 'The store is down.' })
			})
		);
		await openFleet(page);
		await expect(page.getByTestId('approvals-count')).toHaveText('!');
		await expect(page.getByTestId('approvals')).toHaveAccessibleName('Waiting for approval: not known, the list cannot be read');
		await page.getByTestId('approvals').click();
		await expect(page.getByTestId('approvals-problem')).toContainText('The store is down.');
		await expect(page.getByTestId('approvals-none')).toHaveCount(0);

		await page.unroute(pendingList);
		await page.getByTestId('approvals-problem').getByRole('button', { name: 'Try again' }).click();
		await expect(page.getByTestId('approvals-none')).toBeVisible();
		await expect(page.getByTestId('approvals-count')).toHaveText('0');
	});
});

test.describe('untrusted text', () => {
	test('hostile Markdown is rendered as text: no markup, no script link', async ({ page }) => {
		await openFleet(page);
		await ask(page, 'show hostile markdown');

		const answer = dock(page).locator('[data-role="assistant"]').last();
		await expect(answer).toContainText('<img src=x onerror="window.__pwned=1">');
		await expect(answer).toContainText('<script>window.__pwned=1</script>');
		await expect(answer).toContainText('[click me](javascript:window.__pwned=1)');
		await expect(answer.locator('img, script, iframe, b')).toHaveCount(0);
		await expect(answer.locator('a')).toHaveCount(1);
		await expect(answer.locator('a')).toHaveAttribute('href', '/');
		// The unclosed fence runs to the end, as text.
		await expect(answer.locator('pre')).toContainText('<iframe src="https://evil.example"></iframe>');
		await expect(answer.locator('strong').first()).toContainText('bold <b>not bold</b>');
		expect(await page.evaluate(() => (window as unknown as { __pwned?: number }).__pwned)).toBeUndefined();
	});
});
