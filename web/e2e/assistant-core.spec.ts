// The assistant's dock, written to hold against the mock and against the real
// Factory (AIF_BASE_URL), whether the assistant is available there or not: it
// needs only GET /api/assistant, sends no message and changes nothing.

import { expect, test } from '@playwright/test';
import { dock, messageBox, openDock } from './assistant.ts';
import { openFleet } from './tiles.ts';

test('the dock says what GET /api/assistant says, on the main view and on a canvas', async ({ page, request }) => {
	const answer = await request.get('/api/assistant');
	expect(answer.status()).toBe(200);
	const status = (await answer.json()) as { available: boolean; reason?: string };
	expect(typeof status.available).toBe('boolean');

	await openFleet(page);
	await openDock(page);

	const check = async () => {
		if (status.available) {
			await expect(messageBox(page)).toBeEnabled();
			await expect(dock(page).getByTestId('assistant-unavailable')).toHaveCount(0);
		} else {
			const unavailable = dock(page).getByTestId('assistant-unavailable');
			await expect(unavailable).toContainText('The assistant is not available.');
			if (status.reason) await expect(unavailable).toContainText(status.reason.trim().split('\n')[0]!.slice(0, 60));
			await expect(messageBox(page)).toHaveCount(0);
		}
	};
	await check();

	// The header counts what waits for approval, whatever the number.
	await expect(page.getByTestId('approvals-count')).toHaveText(/^\d+$/);

	// The same dock, open as it was, on the canvas of the first integration.
	const first = page.getByTestId('tile').first().getByRole('link').first();
	if ((await first.count()) > 0) {
		await first.click();
		await expect(page).toHaveURL(/\/i\//);
		await expect(dock(page).getByTestId('dock-toggle')).toHaveAttribute('aria-expanded', 'true');
		await check();
	}
});
