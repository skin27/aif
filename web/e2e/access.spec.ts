// Slice 6 against the mock: signing in and out in `oidc` mode, what each
// role may do and why not, withdrawing and approving, personal access
// tokens, autoscaling, the sentinel, a version the sandbox cannot grant,
// and the keyboard in the new panels and forms. Uses the hooks of the mock
// and is skipped against a real Factory; session-core.spec.ts holds what
// runs against one.

import { expect, test, type APIRequestContext, type Page } from '@playwright/test';
import process from 'node:process';
import { ask, card, dock, openDock } from './assistant.ts';
import { draftBar, sidebar } from './design.ts';
import { openFleet, tile } from './tiles.ts';

test.skip(Boolean(process.env.AIF_BASE_URL), 'needs the hooks of the mock');

async function hook(request: APIRequestContext, path: string, data: object = {}) {
	const response = await request.post(`/__mock/${path}`, { data });
	expect(response.ok(), `/__mock/${path}`).toBe(true);
	return response;
}

test.beforeEach(async ({ request }) => {
	await hook(request, 'reset');
});

/** Signs in through the sign-in page as a user with a role, starting at `path`; ends there, live. */
async function signIn(page: Page, request: APIRequestContext, user: { id: string; name: string; role: string }, path = '/') {
	await hook(request, 'auth', { mode: 'oidc', signInAs: { id: user.id, name: user.name, roles: [user.role] } });
	// Another user than one signed in before on this page.
	await page.context().clearCookies();
	await page.goto(path);
	await page.getByTestId('sign-in').click();
	await expect(page.getByTestId('user-name').first()).toHaveText(user.name);
	// The tokens page has no fleet to follow.
	if (!path.startsWith('/tokens')) await expect(page.getByTestId('connection')).toHaveAttribute('data-connection', 'live');
}

test.describe('signing in and out', () => {
	test('in oidc mode: the sign-in page, back to the path, the name in the header, and sign-out', async ({ page, request }) => {
		await hook(request, 'auth', { mode: 'oidc', signInAs: { id: 'ann', name: 'Ann Example', roles: ['operator'] } });
		await page.goto('/i/orders?tab=notes');
		const signInLink = page.getByTestId('sign-in');
		await expect(signInLink).toHaveAttribute('href', '/auth/login?redirect=%2Fi%2Forders%3Ftab%3Dnotes');
		await expect(page.getByTestId('tile')).toHaveCount(0);

		await signInLink.click();
		await expect(page).toHaveURL(/\/i\/orders\?tab=notes$/);
		await expect(page.getByTestId('user-name')).toHaveText('Ann Example');
		await expect(page.getByTestId('user-role')).toHaveText('operator');

		await page.getByTestId('user-menu-button').click();
		await expect(page.getByTestId('user-roles')).toContainText('Your role is operator');
		await page.getByTestId('sign-out').click();
		await expect(page).toHaveURL(/\/$/);
		await expect(page.getByTestId('sign-in')).toBeVisible();
		expect(((await (await page.request.get('/api/session')).json()) as { authenticated: boolean }).authenticated).toBe(false);
	});

	test('a sign-in that fails says why, plainly', async ({ page, request }) => {
		await hook(request, 'auth', { mode: 'oidc', signInAs: { id: 'ann', name: 'Ann', roles: ['viewer'] }, nextError: 'denied' });
		await page.goto('/');
		await page.getByTestId('sign-in').click();
		await expect(page).toHaveURL(/\/\?authError=denied$/);
		await expect(page.getByTestId('auth-error')).toContainText('refused or cancelled');
		// The next try comes back to /, without the error.
		await expect(page.getByTestId('sign-in')).toHaveAttribute('href', '/auth/login?redirect=%2F');

		// A word the contract does not have is a failed sign-in: its text is never shown.
		await page.goto(`/?authError=${encodeURIComponent('Your account is locked, call 555 0100')}`);
		await expect(page.getByTestId('auth-error')).toContainText('could not be had or verified');
		await expect(page.locator('body')).not.toContainText('555 0100');
	});

	test('a session that ends returns the page to the sign-in, keeping the path', async ({ page, request }) => {
		await signIn(page, request, { id: 'ann', name: 'Ann', role: 'viewer' }, '/i/pricing');
		await hook(request, 'auth', { endSessions: true });
		await expect(page.getByTestId('session-ended')).toBeVisible({ timeout: 20_000 });
		await expect(page).toHaveURL(/\/i\/pricing$/);
		await expect(page.getByTestId('sign-in')).toHaveAttribute('href', '/auth/login?redirect=%2Fi%2Fpricing');
		await page.getByTestId('sign-in').click();
		await expect(page).toHaveURL(/\/i\/pricing$/);
		await expect(page.getByTestId('user-name')).toHaveText('Ann');
	});

	test('a user without a role is told so', async ({ page, request }) => {
		await hook(request, 'auth', { mode: 'oidc', signInAs: { id: 'cy', name: 'Cy', roles: [] } });
		await page.goto('/');
		await page.getByTestId('sign-in').click();
		await expect(page.getByTestId('no-role')).toContainText('You are signed in as Cy');
		await expect(page.getByTestId('tile')).toHaveCount(0);
	});
});

test.describe('roles', () => {
	test('a viewer looks at everything, cannot act, and sees why', async ({ page, request }) => {
		await signIn(page, request, { id: 'vic', name: 'Vic', role: 'viewer' });
		await expect(page.getByTestId('read-only')).toContainText('needs the role operator; your highest role is viewer');

		const ticker = tile(page, 'ticker');
		const button = ticker.locator('button.command');
		await expect(button).toHaveAttribute('aria-disabled', 'true');
		await expect(button).toHaveAttribute('title', /needs the role operator/);
		await expect(ticker.getByTestId('denied')).toHaveText(/needs the role operator/);
		// Pressed all the same (it keeps the focus, so it can be pressed): nothing happens.
		await button.click({ force: true });
		// On purpose a plain wait: the assertion is that nothing happens in it.
		await page.waitForTimeout(500);
		await expect(ticker).toHaveAttribute('data-state', 'running');
		await expect(ticker.getByTestId('problem')).toHaveCount(0);

		const pricing = tile(page, 'pricing');
		await expect(pricing.getByTestId('scale')).toHaveAttribute('data-disabled', '');
		await expect(pricing.getByTestId('scale-why')).toHaveText(/needs the role operator/);

		await openDock(page);
		await expect(dock(page).getByTestId('new-conversation')).toBeDisabled();
		await expect(dock(page).getByTestId('compose-why')).toContainText('Talking with the assistant needs the role operator');
		await expect(dock(page).getByRole('textbox', { name: 'Message the assistant' })).toBeDisabled();

		await page.getByTestId('sentinel').click();
		await expect(page.getByTestId('sentinel-run')).toBeDisabled();
		await expect(page.getByTestId('sentinel-run-why')).toContainText('needs the role operator');
		await expect(page.getByTestId('sentinel-schedule-why')).toContainText('needs the role admin');
		await page.getByTestId('sentinel-close').click();

		// The design view: read-only, saying why.
		await page.goto('/i/orders');
		await expect(sidebar(page).getByTestId('scaling-denied')).toContainText('needs the role operator');
		await expect(sidebar(page).getByTestId('source-text')).toHaveAttribute('readonly', '');
		await expect(sidebar(page).getByTestId('source-label')).toContainText('Read-only: Changing the integration needs the role operator');
		await page.goto('/i/orders?tab=notes');
		await expect(sidebar(page).getByTestId('note-denied')).toContainText('Writing notes needs the role operator');
		await expect(sidebar(page).getByTestId('note-add')).toHaveCount(0);
		await page.goto('/i/orders?tab=version');
		await expect(sidebar(page).getByTestId('version').first()).toBeVisible();
		await page.goto('/i/invoices?tab=version');
		await expect(sidebar(page).locator('[data-testid="version"][data-number="2"] [data-testid="deploy-version"]')).toBeDisabled();
		await expect(draftBar(page).getByTestId('deploy-shown')).toHaveAttribute('title', /needs the role operator/);
	});

	test("an operator acts, cannot approve, and withdraws their own assistant's proposal", async ({ page, request }) => {
		await signIn(page, request, { id: 'ann', name: 'Ann Example', role: 'operator' });
		await expect(page.getByTestId('read-only')).toHaveCount(0);
		await expect(tile(page, 'ticker').locator('button.command')).not.toHaveAttribute('aria-disabled', 'true');

		await openDock(page);
		await ask(page, 'stop ticker');
		const proposal = card(dock(page));
		await expect(proposal.getByTestId('card-requested-by')).toHaveText("Proposed by the assistant, in Ann Example's conversation");
		await expect(proposal.getByTestId('approve')).toHaveCount(0);
		await expect(proposal.getByTestId('approve-why')).toContainText('Approving a change request needs the role approver');
		await expect(proposal.getByTestId('reject')).toHaveText('Withdraw…');

		await proposal.getByTestId('reject').click();
		await proposal.getByTestId('reject-reason').fill('Changed my mind');
		await proposal.getByTestId('confirm-reject').click();
		await expect(proposal).toHaveAttribute('data-status', 'rejected');
		await expect(proposal.getByTestId('card-decided-by')).toHaveText('Decided by Ann Example');
		await expect(tile(page, 'ticker')).toHaveAttribute('data-state', 'running');

		// The operator plays and stops by hand.
		await tile(page, 'ticker').locator('button.command').click();
		await expect(tile(page, 'ticker')).toHaveAttribute('data-state', 'stopped');
	});

	test("an operator cannot withdraw another's proposal: the sentinel's has no Reject", async ({ page, request }) => {
		await signIn(page, request, { id: 'ann', name: 'Ann', role: 'operator' });
		await page.getByTestId('sentinel').click();
		await page.getByTestId('sentinel-run').click();
		await expect(page.getByTestId('sentinel-result')).toHaveText('Triaged');
		await page.getByTestId('sentinel-close').click();
		await page.getByTestId('approvals').click();
		const proposal = card(page.getByTestId('approvals-panel')).first();
		await expect(proposal.getByTestId('card-requested-by')).toHaveText('Proposed by the sentinel');
		await expect(proposal.getByTestId('reject')).toHaveCount(0);
		await expect(proposal.getByTestId('approve')).toHaveCount(0);
		await expect(proposal.getByTestId('approve-why')).toBeVisible();
	});

	test('an approver approves, and the card says who decided', async ({ page, request }) => {
		await signIn(page, request, { id: 'abe', name: 'Abe', role: 'approver' });
		await openDock(page);
		await ask(page, 'stop ticker');
		const proposal = card(dock(page));
		await expect(proposal.getByTestId('reject')).toHaveText('Reject…');
		await proposal.getByTestId('approve').click();
		await expect(proposal).toHaveAttribute('data-status', 'executed');
		await expect(proposal.getByTestId('card-decided-by')).toHaveText('Decided by Abe');
		await expect(tile(page, 'ticker')).toHaveAttribute('data-state', 'stopped');
	});

	test("an admin reads another user's conversation, read-only, with its owner named", async ({ page, request, browser }) => {
		await signIn(page, request, { id: 'ann', name: 'Ann', role: 'operator' });
		await openDock(page);
		await ask(page, 'hello there');

		const other = await browser.newContext();
		const admin = await other.newPage();
		await signIn(admin, request, { id: 'ada', name: 'Ada', role: 'admin' });
		await openDock(admin);
		await dock(admin).getByTestId('conversations-toggle').click();
		await dock(admin).getByTestId('scope-everyone').click();
		await expect(dock(admin).getByTestId('conversation-owner-name')).toHaveText('Ann');
		await dock(admin).getByTestId('conversation').first().click();
		await expect(dock(admin).getByTestId('conversation-owner')).toContainText("Ann's conversation");
		await expect(dock(admin).getByTestId('compose-why')).toContainText('only its owner writes to it');
		await expect(dock(admin).getByRole('textbox', { name: 'Message the assistant' })).toBeDisabled();
		await expect(dock(admin).getByTestId('delete-conversation')).toHaveCount(0);
		await other.close();
	});
});

test.describe('personal access tokens', () => {
	test('made from the user menu, its value copied once and never shown again, then deleted', async ({ page, context }) => {
		await context.grantPermissions(['clipboard-read', 'clipboard-write']);
		await openFleet(page);
		await page.getByTestId('user-menu-button').click();
		await page.getByTestId('menu-tokens').click();
		await expect(page).toHaveURL(/\/tokens$/);
		await expect(page.getByTestId('tokens-none')).toBeVisible();

		await page.getByTestId('token-name').fill('deploy script');
		await page.getByTestId('token-role-operator').check();
		await page.getByTestId('token-days').fill('7');
		await page.getByTestId('token-create').click();

		const created = page.getByTestId('token-created');
		await expect(created.getByRole('heading')).toBeFocused();
		await expect(page.getByTestId('token-warning')).toContainText('It will not be shown again');
		const value = await page.getByTestId('token-value').inputValue();
		expect(value).toMatch(/^aif_pat_/);
		await page.getByTestId('token-copy').click();
		await expect(page.getByTestId('token-copied')).toHaveText('Copied to the clipboard.');
		expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(value);

		const row = page.getByTestId('token');
		await expect(row).toHaveCount(1);
		await expect(row).toContainText('deploy script');
		await expect(row).toContainText('operator');
		await expect(row).toContainText('Never');

		// It works as a token.
		const used = await page.request.get('/api/session', { headers: { Authorization: `Bearer ${value}` } });
		expect(await used.json()).toMatchObject({ authenticated: true, roles: ['viewer', 'operator'] });

		await page.getByTestId('token-done').click();
		await expect(page.getByTestId('token-value')).toHaveCount(0);
		await expect(page.getByTestId('token-name')).toBeFocused();
		await page.reload();
		await expect(page.getByTestId('token')).toHaveCount(1);
		await expect(page.locator('body')).not.toContainText(value);

		await page.getByTestId('token-revoke').click();
		await page.getByTestId('confirm-revoke-token').getByTestId('confirm').click();
		await expect(page.getByTestId('tokens-none')).toBeVisible();
		expect((await page.request.get('/api/integrations', { headers: { Authorization: `Bearer ${value}` } })).status()).toBe(401);
	});

	test('a role one does not have is not offered; an admin lists everyone\'s', async ({ page, request }) => {
		await signIn(page, request, { id: 'ann', name: 'Ann', role: 'operator' }, '/tokens');
		await expect(page.getByTestId('token-role-viewer')).toBeVisible();
		await expect(page.getByTestId('token-role-operator')).toBeVisible();
		await expect(page.getByTestId('token-role-approver')).toHaveCount(0);
		await expect(page.getByTestId('tokens-whose')).toHaveCount(0);
		await page.getByTestId('token-name').fill('ci');
		await page.getByTestId('token-create').click();
		await expect(page.getByTestId('token-created')).toBeVisible();

		await signIn(page, request, { id: 'ada', name: 'Ada', role: 'admin' }, '/tokens');
		await page.getByTestId('tokens-whose-choice').selectOption('everyone');
		await page.getByTestId('tokens-whose-show').click();
		await expect(page).toHaveURL(/\/tokens\?user=\*$/);
		await expect(page.getByTestId('token')).toHaveCount(1);
		await expect(page.getByTestId('token')).toContainText('Ann');
		await expect(page.getByTestId('token-form')).toHaveCount(0);
	});
});

test.describe('autoscaling', () => {
	test('turned on in the Scaling section, its steps shown, and turned off by a scale by hand', async ({ page, request }) => {
		await hook(request, 'integrations/pricing/load', { inFlight: 35 });
		await page.goto('/i/pricing');
		const form = sidebar(page).getByTestId('autoscale-form');
		await form.getByTestId('autoscale-enabled').check();
		await form.getByTestId('autoscale-target').fill('10');
		await form.getByTestId('autoscale-cooldown').fill('30');
		await form.getByTestId('autoscale-save').click();
		await expect(form.getByTestId('autoscale-done')).toHaveText('Autoscaling is on.');
		await expect(sidebar(page).getByTestId('autoscale-last')).toContainText('scaled up from 2 to 4');
		await expect(sidebar(page).getByTestId('autoscale-last')).toContainText('in flight 35 over 2 ready instances, target 10');

		await openFleet(page);
		const pricing = tile(page, 'pricing');
		await expect(pricing.getByTestId('autoscale')).toHaveAttribute('data-state', 'on');
		await expect(pricing.getByTestId('autoscale-step')).toContainText('2 → 4');
		await expect(pricing.getByTestId('scale')).toHaveAttribute('title', /Autoscaling is on: setting a number by hand turns it off/);

		await pricing.getByTestId('scale-less').click();
		await expect(pricing.getByTestId('autoscale')).toHaveAttribute('data-state', 'off');
		await expect(pricing.getByTestId('autoscale')).toContainText('Autoscale off: scaled by local');
		// The last step is kept, and said.
		await expect(pricing.getByTestId('autoscale-step')).toContainText('last 2 → 4');
		await expect(pricing.getByTestId('scale-value')).toHaveText('3');

		await page.goto('/i/pricing');
		await expect(sidebar(page).getByTestId('autoscale-off')).toContainText('because local scaled it by hand');
		await openFleet(page);
		await tile(page, 'pricing').getByTestId('autoscale-resume').click();
		await expect(tile(page, 'pricing').getByTestId('autoscale')).toHaveAttribute('data-state', 'on');
	});

	test('a singleton says it cannot autoscale', async ({ page }) => {
		await page.goto('/i/ticker');
		await expect(sidebar(page).getByTestId('autoscale-singleton')).toContainText('A singleton cannot autoscale');
		await expect(sidebar(page).getByTestId('autoscale-form')).toHaveCount(0);
	});
});

test.describe('the sentinel', () => {
	test('Run now from the header; what it found; its conversation read-only in the dock', async ({ page }) => {
		await openFleet(page);
		const button = page.getByTestId('sentinel');
		await expect(page.getByTestId('sentinel-state')).toHaveText('off');
		await button.click();
		const panel = page.getByTestId('sentinel-panel');
		await expect(panel.getByTestId('sentinel-schedule')).toHaveText('Off');
		await expect(panel.getByTestId('sentinel-last')).toHaveText('Never');
		await panel.getByTestId('sentinel-run').click();
		await expect(panel.getByTestId('sentinel-running')).toHaveText('A run is running');
		await expect(panel.getByTestId('sentinel-result')).toHaveText('Triaged');
		await expect(panel.getByTestId('sentinel-running')).toHaveText('Not running');
		await expect(panel.getByTestId('sentinel-found')).toHaveText(['edi-inbound', 'ledger-sync']);
		await expect(panel.getByTestId('sentinel-wrote')).toContainText('2 notes written, 1 change request proposed');

		await panel.getByTestId('sentinel-open-run').click();
		await expect(panel).not.toBeVisible();
		await expect(dock(page).getByTestId('conversation-owner')).toContainText('A run of the sentinel');
		await expect(dock(page).locator('[data-role="note"]').first()).toContainText('The sentinel found 2 integrations');
		await expect(dock(page).getByTestId('compose-why')).toContainText('nobody writes to it');
		await expect(card(dock(page)).getByTestId('card-requested-by')).toHaveText('Proposed by the sentinel');
		await expect(page.getByTestId('approvals-count')).toHaveText('1');

		// Its note, by the sentinel.
		await page.goto('/i/edi-inbound?tab=notes');
		await expect(sidebar(page).getByTestId('note-author')).toContainText('By the sentinel (AI)');
	});

	test('an admin turns it on and sets its interval', async ({ page }) => {
		await openFleet(page);
		await page.getByTestId('sentinel').click();
		const panel = page.getByTestId('sentinel-panel');
		await panel.getByTestId('sentinel-enabled').check();
		await panel.getByTestId('sentinel-interval').fill('2');
		await panel.getByTestId('sentinel-save').click();
		await expect(panel.getByTestId('sentinel-interval-error')).toContainText('5 to 1440');
		await expect(panel.getByTestId('sentinel-interval')).toBeFocused();
		await panel.getByTestId('sentinel-interval').fill('30');
		await panel.getByTestId('sentinel-save').click();
		await expect(panel.getByTestId('sentinel-saved')).toHaveText('Schedule saved.');
		await expect(panel.getByTestId('sentinel-schedule')).toHaveText('On, every 30 minutes');
		await expect(panel.getByTestId('sentinel-next')).not.toHaveText('None while it is off');
		await panel.getByTestId('sentinel-close').click();
		await expect(page.getByTestId('sentinel-state')).toHaveText('on');
	});
});

test.describe('capabilities before deploy', () => {
	test('a version the sandbox cannot grant is warned of before deploy, and refused with its capabilities', async ({ page, request }) => {
		await hook(request, 'integrations/invoices/ungrantable-version', {});
		await page.goto('/i/invoices?rev=4&tab=version');
		await expect(draftBar(page).getByTestId('version-ungrantable')).toContainText('Version 4 needs a capability the sandbox cannot grant: net.connect ${host}:443');
		const listed = sidebar(page).getByTestId('version-capability-list').locator('[data-ungrantable]');
		await expect(listed).toHaveCount(1);
		await expect(listed.getByTestId('ungrantable-mark')).toHaveText('ungrantable');
		await expect(listed).toContainText('${host}:443');

		await draftBar(page).getByTestId('deploy-shown').click();
		const confirm = page.getByTestId('confirm-deploy');
		await expect(confirm.getByTestId('confirm-ungrantable')).toContainText('The Factory refuses to deploy or play it');
		await confirm.getByTestId('confirm').click();
		const problem = draftBar(page).getByTestId('deploy-problem');
		await expect(problem).toContainText('The deploy did not work');
		await expect(problem.getByTestId('deploy-ungrantable').getByTestId('capability')).toContainText('net.connect ${host}:443');
		await expect(draftBar(page).getByTestId('deployed-tag')).toHaveCount(0);
	});

	test('Play of such a version warns first; tried anyway, it is refused with its capabilities', async ({ page, request }) => {
		await request.put('/__mock/integrations/legacy', { data: { name: 'Legacy', state: 'stopped', source: '# reaches ${host}\nflow main {}' } });
		await openFleet(page);
		const legacy = tile(page, 'legacy');
		await legacy.locator('button.command').click();
		await expect(legacy.getByTestId('play-warning')).toContainText('Version 1 needs a capability the sandbox cannot grant');
		await expect(legacy).toHaveAttribute('data-state', 'stopped');
		await legacy.getByTestId('play-anyway').click();
		await expect(legacy.getByTestId('problem')).toContainText('Play did not work');
		await expect(legacy.getByTestId('play-ungrantable').getByTestId('capability')).toContainText('${host}:443');
	});

	test('a valid draft that needs what cannot be granted is warned of in the draft bar; the sidebar lists the grants', async ({ page, request }) => {
		const source = ((await (await request.get('/api/integrations/orders/versions/1')).json()) as { source: string }).source;
		await request.put('/api/integrations/orders/draft', { data: { source: `# posts to \${host}\n${source}` } });
		await page.goto('/i/orders');
		await expect(draftBar(page).getByTestId('draft-ungrantable')).toContainText('This draft needs a capability the sandbox cannot grant');
		await expect(draftBar(page).getByTestId('save')).toBeEnabled();
		await page.goto('/i/pricing');
		await expect(sidebar(page).getByTestId('grants')).toContainText('net.listen');
		await expect(sidebar(page).getByTestId('grant-list')).toContainText(':4080');
	});
});

test.describe('the keyboard', () => {
	test('the user menu opens and closes from the keyboard, and gives the focus back', async ({ page }) => {
		await openFleet(page);
		const button = page.getByTestId('user-menu-button');
		await button.focus();
		await page.keyboard.press('Enter');
		await expect(page.getByTestId('menu-tokens')).toBeFocused();
		await page.keyboard.press('Escape');
		await expect(page.getByTestId('user-menu-panel')).toHaveCount(0);
		await expect(button).toBeFocused();
		await page.keyboard.press('Enter');
		await page.keyboard.press('Enter');
		await expect(page).toHaveURL(/\/tokens$/);
	});

	test('the sentinel panel is a dialog: Tab reaches Run now, Escape closes it and the focus comes back', async ({ page }) => {
		await openFleet(page);
		const button = page.getByTestId('sentinel');
		await button.focus();
		await page.keyboard.press('Enter');
		const panel = page.getByTestId('sentinel-panel');
		await expect(panel).toBeVisible();
		await expect(panel.getByTestId('sentinel-run')).toBeVisible();
		for (let index = 0; index < 8 && !(await panel.getByTestId('sentinel-run').evaluate((element) => element === document.activeElement)); index++) {
			await page.keyboard.press('Tab');
		}
		await expect(panel.getByTestId('sentinel-run')).toBeFocused();
		await page.keyboard.press('Enter');
		await expect(panel.getByTestId('sentinel-result')).toHaveText('Triaged');
		await page.keyboard.press('Escape');
		await expect(panel).not.toBeVisible();
		await expect(button).toBeFocused();
	});

	test('a token is made with the keyboard alone', async ({ page }) => {
		await page.goto('/tokens');
		await page.getByTestId('token-name').focus();
		await page.keyboard.type('keyboard token');
		await page.keyboard.press('Tab');
		await expect(page.getByTestId('token-role-viewer')).toBeFocused();
		await page.keyboard.press('ArrowDown');
		await expect(page.getByTestId('token-role-operator')).toBeChecked();
		await page.keyboard.press('Tab');
		await expect(page.getByTestId('token-days')).toBeFocused();
		await page.keyboard.press('Control+A');
		await page.keyboard.type('400');
		await page.keyboard.press('Enter');
		await expect(page.getByTestId('token-days-error')).toContainText('1 to 365');
		await expect(page.getByTestId('token-days')).toBeFocused();
		await page.keyboard.press('Control+A');
		await page.keyboard.type('90');
		await page.keyboard.press('Enter');
		await expect(page.getByTestId('token-created').getByRole('heading')).toBeFocused();
		await expect(page.getByTestId('token')).toContainText('operator');
	});

	test('autoscaling is set with the keyboard alone', async ({ page }) => {
		await page.goto('/i/pricing');
		const form = sidebar(page).getByTestId('autoscale-form');
		await form.getByTestId('autoscale-enabled').focus();
		await page.keyboard.press('Space');
		await expect(form.getByTestId('autoscale-enabled')).toBeChecked();
		await page.keyboard.press('Tab');
		await expect(form.getByTestId('autoscale-target')).toBeFocused();
		await page.keyboard.press('Control+A');
		await page.keyboard.type('0');
		await page.keyboard.press('Enter');
		await expect(form.getByTestId('autoscale-target-error')).toContainText('from 1 to 10000');
		await expect(form.getByTestId('autoscale-target')).toBeFocused();
		await page.keyboard.press('Control+A');
		await page.keyboard.type('20');
		await page.keyboard.press('Enter');
		await expect(form.getByTestId('autoscale-done')).toHaveText('Autoscaling is on.');
	});
});
