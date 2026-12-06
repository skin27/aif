// What the specs of the design view share: how to find a canvas, a node,
// the draft bar and the sidebar.

import { expect, type Locator, type Page } from '@playwright/test';

export function flowNode(page: Page, id: string): Locator {
	return page.locator(`[data-testid="flow-node"][data-id="${id}"]`);
}

export function stepNode(page: Page, id: string): Locator {
	return page.locator(`[data-testid="step-node"][data-id="${id}"]`);
}

export function draftBar(page: Page): Locator {
	return page.getByTestId('draft-bar');
}

export function sidebar(page: Page): Locator {
	return page.getByTestId('sidebar');
}

export function option(page: Page, name: string): Locator {
	return sidebar(page).locator(`[data-testid="option"][data-option="${name}"]`);
}

/** Waits until the canvas is laid out and fitted: its nodes are on screen. */
export async function canvasReady(page: Page, kind: 'integration' | 'flow'): Promise<Locator> {
	const canvas = page.getByTestId(`${kind}-canvas`);
	await expect(canvas).toHaveAttribute('data-laid-out', '');
	await expect(canvas).toHaveAttribute('data-settled', '');
	const node = canvas.locator(`[data-testid="${kind === 'integration' ? 'flow' : 'step'}-node"]`).first();
	await expect(node).toBeInViewport();
	return canvas;
}

/** Zooms the canvas out with the wheel until the URL leaves the flow canvas. */
export async function zoomOutOf(page: Page, canvas: Locator): Promise<void> {
	const box = await canvas.boundingBox();
	if (!box) throw new Error('the canvas is not on screen');
	await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
	for (let turn = 0; turn < 40 && /\/f\//.test(new URL(page.url()).pathname); turn++) {
		await page.mouse.wheel(0, 240);
		await page.waitForTimeout(60);
	}
}

/** Discards the draft through the bar, when there is one. */
export async function discardDraftIfAny(page: Page): Promise<void> {
	const discard = draftBar(page).getByTestId('discard');
	if (await discard.isVisible()) {
		await discard.click();
		await page.getByTestId('confirm-discard').getByTestId('confirm').click();
		await expect(discard).toHaveCount(0);
	}
}
