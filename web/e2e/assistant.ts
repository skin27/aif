// What the specs of the assistant share: the dock, sending a message and
// waiting for its turn to end, a card.

import { expect, type Locator, type Page } from '@playwright/test';

export function dock(page: Page): Locator {
	return page.getByRole('complementary', { name: 'Assistant' });
}

export function messageBox(page: Page): Locator {
	return dock(page).getByRole('textbox', { name: 'Message the assistant' });
}

/** Opens the dock when it is closed. */
export async function openDock(page: Page): Promise<void> {
	const toggle = dock(page).getByTestId('dock-toggle');
	if ((await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click();
	await expect(toggle).toHaveAttribute('aria-expanded', 'true');
}

/** Sends a message with Enter and waits until the assistant's turn has ended. */
export async function ask(page: Page, text: string): Promise<void> {
	const answers = dock(page).locator('[data-role="assistant"]');
	const before = await answers.count();
	const box = messageBox(page);
	await box.fill(text);
	await box.press('Enter');
	await expect(answers).toHaveCount(before + 1);
	await expect(dock(page).locator('[data-streaming]')).toHaveCount(0);
	await expect(messageBox(page)).toBeEnabled();
}

export function card(scope: Page | Locator): Locator {
	return scope.getByTestId('approval-card');
}
