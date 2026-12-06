// The scaling of every tile, written to hold against the mock and against the
// real Factory (AIF_BASE_URL), also one of slice 3 that sends no `scaling`:
// what GET /api/integrations says is what the tiles show, and a tile without
// scaling shows no control, without an error. It changes nothing.

import { expect, test } from '@playwright/test';
import { openFleet, tile } from './tiles.ts';

type Summary = {
	id: string;
	desiredState: string;
	replicas: { desired: number; ready: number; wanted?: number };
	scaling?: { class: string; reason?: string; minReplicas: number; maxReplicas: number };
};

test('each tile shows the scaling the Factory says, and nothing when it says none', async ({ page, request }) => {
	const errors: string[] = [];
	page.on('pageerror', (error) => errors.push(error.message));
	page.on('console', (message) => {
		if (message.type() === 'error') errors.push(message.text());
	});

	const answer = await request.get('/api/integrations');
	expect(answer.status()).toBe(200);
	const { integrations } = (await answer.json()) as { integrations: Summary[] };

	await openFleet(page);
	for (const summary of integrations) {
		const card = tile(page, summary.id);
		await expect(card).toBeVisible();
		await expect(card.getByTestId('replicas')).toHaveText(new RegExp(`^\\d+/\\d+\\s*ready$`));
		const control = card.getByTestId('scale');
		if (!summary.scaling) {
			await expect(control).toHaveCount(0);
			continue;
		}
		const value = control.getByRole('spinbutton');
		await expect(control).toHaveAttribute('data-class', summary.scaling.class);
		await expect(value).toHaveAttribute('aria-valuemin', String(Math.max(1, summary.scaling.minReplicas)));
		if (summary.scaling.class === 'singleton') {
			await expect(value).toHaveAttribute('aria-disabled', 'true');
			if (summary.scaling.reason) await expect(control).toHaveAttribute('title', new RegExp(summary.scaling.reason.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
		} else {
			// What it runs when it runs, kept across Stop and Play.
			const wanted = summary.replicas.wanted ?? (summary.desiredState === 'running' ? summary.replicas.desired : undefined);
			if (wanted !== undefined) await expect(value).toHaveText(String(wanted));
			await expect(value).toHaveAttribute('aria-valuemax', String(Math.min(100, summary.scaling.maxReplicas)));
		}
	}

	expect(errors).toEqual([]);
});
