// The demo of slice 2, written to hold against the mock and against the real
// Factory (AIF_BASE_URL) with integration `orders` (examples/orders.dil;
// AIF_E2E_DESIGN_INTEGRATION): open it, change `period` of step `tick` of
// flow `intake`, save the next version, deploy it, and see the tile show it.
// It uses no hook of the mock, and it leaves the integration on the new
// version.

import { expect, test } from '@playwright/test';
import process from 'node:process';
import { canvasReady, discardDraftIfAny, draftBar, flowNode, option, sidebar, stepNode } from './design.ts';
import { openFleet, tile } from './tiles.ts';

const id = process.env.AIF_E2E_DESIGN_INTEGRATION ?? 'orders';

// The workbench validates, and a real runtime takes its time to start.
const SETTLES = { timeout: 30_000 };

test('change an option, save the next version, deploy it, and the tile shows it', async ({ page }) => {
	test.setTimeout(120_000);
	await openFleet(page);
	const card = tile(page, id);
	await expect(card, `the Factory has no integration "${id}"`).toBeVisible();

	await card.getByRole('link').first().click();
	await expect(page).toHaveURL(new RegExp(`/i/${id}$`));
	await canvasReady(page, 'integration');
	// What an earlier run left behind is not this run's business.
	await discardDraftIfAny(page);

	await flowNode(page, 'intake').dblclick();
	await expect(page).toHaveURL(new RegExp(`/i/${id}/f/intake$`));
	await canvasReady(page, 'flow');
	await stepNode(page, 'tick').click();
	await expect(sidebar(page).getByTestId('subject-title')).toHaveText('tick');

	const input = option(page, 'period').getByRole('spinbutton');
	await expect(input).not.toHaveValue('');
	const before = Number(await input.inputValue());
	const after = before === 2500 ? 3000 : 2500;
	await input.fill(String(after));
	await input.press('Enter');

	await expect(draftBar(page).getByTestId('change-count')).toHaveText('1 change', SETTLES);
	await expect(draftBar(page).getByTestId('validity')).toContainText('Valid', SETTLES);
	await expect(stepNode(page, 'tick')).toHaveAttribute('data-change', 'changed');

	const save = draftBar(page).getByTestId('save');
	const label = (await save.textContent()) ?? '';
	const next = Number(/v(\d+)/.exec(label)?.[1]);
	expect(next).toBeGreaterThan(1);
	await draftBar(page).getByTestId('save-message').fill(`period ${after}, from the end-to-end test`);
	await save.click();
	await expect(draftBar(page)).toContainText(`Version ${next}`, SETTLES);

	await draftBar(page).getByTestId('deploy-shown').click();
	await page.getByTestId('confirm-deploy').getByTestId('confirm').click();
	await expect(draftBar(page).getByTestId('deployed-tag')).toBeVisible(SETTLES);

	await page.getByRole('link', { name: 'Factory' }).click();
	await expect(tile(page, id).getByTestId('deployed-version')).toHaveText(`v${next}`, SETTLES);
});
