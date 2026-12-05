// What the specs share: how to find a tile and read it.

import { expect, type Locator, type Page } from '@playwright/test';

export function tile(page: Page, id: string): Locator {
	return page.locator(`[data-testid="tile"][data-id="${id}"]`);
}

/** The Play or Stop button of a tile. */
export function command(tileLocator: Locator): Locator {
	return tileLocator.locator('button.command');
}

/** The exact value of a count, whatever the tile shows for it. */
export async function count(
	tileLocator: Locator,
	name: 'processed' | 'inFlight' | 'failed'
): Promise<number> {
	const value = await tileLocator.locator(`[data-count="${name}"]`).getAttribute('data-value');
	return Number(value);
}

/** Opens the main view and waits for the stream to be live. */
export async function openFleet(page: Page, url = '/'): Promise<void> {
	await page.goto(url);
	await expect(page.getByTestId('connection')).toHaveAttribute('data-connection', 'live');
}
