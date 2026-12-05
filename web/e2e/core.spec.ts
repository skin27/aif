// The demo of slice 1, written to hold against the mock and against the real
// Factory (AIF_BASE_URL): a ticking integration counts up live, Stop freezes
// it and shows it stopped, Play resumes it. It uses no hook of the mock and
// leaves the integration running, as it found it.

import { expect, test } from '@playwright/test';
import process from 'node:process';
import { command, count, openFleet, tile } from './tiles.ts';

const id = process.env.AIF_E2E_INTEGRATION ?? 'ticker';

// A real runtime takes its time to start and to drain.
const SETTLES = { timeout: 30_000 };

test.describe.configure({ mode: 'serial' });

test.beforeEach(async ({ page }) => {
	await openFleet(page);
	const ticker = tile(page, id);
	await expect(ticker, `the Factory has no integration "${id}"`).toBeVisible();

	// The test starts from a running integration, whatever an earlier run left.
	if ((await command(ticker).getAttribute('data-command')) === 'play') {
		await command(ticker).click();
	}
	await expect(ticker).toHaveAttribute('data-state', 'running', SETTLES);
});

test('the tile of a ticking integration counts up live', async ({ page }) => {
	const ticker = tile(page, id);
	await expect(ticker.locator('.badge')).toHaveText('Running');

	const first = await count(ticker, 'processed');
	await expect.poll(() => count(ticker, 'processed'), SETTLES).toBeGreaterThan(first);

	// And again: it keeps counting, without a reload.
	const second = await count(ticker, 'processed');
	await expect.poll(() => count(ticker, 'processed'), SETTLES).toBeGreaterThan(second);
});

test('Stop freezes the tile and shows it stopped; Play resumes it', async ({ page }) => {
	const ticker = tile(page, id);
	const button = command(ticker);

	// Something to freeze: it has processed at least one message.
	await expect.poll(() => count(ticker, 'processed'), SETTLES).toBeGreaterThan(0);

	await expect(button).toHaveText('Stop');
	await button.click();

	await expect(ticker).toHaveAttribute('data-state', 'stopped', SETTLES);
	await expect(ticker.locator('.badge')).toHaveText('Stopped');
	await expect(button).toHaveText('Play');
	await expect(button).not.toHaveAttribute('aria-busy', 'true');
	expect(await count(ticker, 'inFlight')).toBe(0);

	// Frozen: the count stays, it is not reset and it does not move.
	const frozen = await count(ticker, 'processed');
	expect(frozen).toBeGreaterThan(0);
	// On purpose a plain wait: the assertion is that nothing happens in it.
	await page.waitForTimeout(3000);
	expect(await count(ticker, 'processed')).toBe(frozen);

	await button.click();

	await expect(ticker).toHaveAttribute('data-state', 'running', SETTLES);
	await expect(ticker.locator('.badge')).toHaveText('Running');
	await expect(button).toHaveText('Stop');
	await expect.poll(() => count(ticker, 'processed'), SETTLES).toBeGreaterThan(frozen);
});
