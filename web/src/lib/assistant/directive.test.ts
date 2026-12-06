import { describe, expect, it, vi } from 'vitest';
import { UiStore } from '../stores/ui.svelte.ts';
import { applyDirective } from './directive.ts';

function target(path: string) {
	const ui = new UiStore();
	let where = path;
	const navigate = vi.fn(async (href: string) => {
		where = new URL(href, 'http://app').pathname;
	});
	return { ui, navigate, where: () => where };
}

describe('a UI directive', () => {
	it('filterTiles sets the filter through UiStore, on the main view', async () => {
		const page = target('/');
		await applyDirective({ action: 'filterTiles', filter: { states: ['failed'], query: 'edi' } }, page);

		expect(page.navigate).not.toHaveBeenCalled();
		expect(page.ui.states).toEqual(['failed']);
		expect(page.ui.query).toBe('edi');
	});

	it('filterTiles from a canvas goes to the main view first; an empty filter clears it', async () => {
		const page = target('/i/orders');
		page.ui.query = 'old';
		await applyDirective({ action: 'filterTiles', filter: {} }, page);

		expect(page.navigate).toHaveBeenCalledWith('/');
		expect(page.ui.active).toBe(false);
	});

	it('open goes to the canvas of the integration, the flow, with the step selected', async () => {
		const page = target('/');
		await applyDirective({ action: 'open', integration: 'orders' }, page);
		await applyDirective({ action: 'open', integration: 'orders', flow: 'intake' }, page);
		await applyDirective({ action: 'open', integration: 'orders', flow: 'intake', step: 'tick' }, page);
		await applyDirective({ action: 'open', integration: 'orders', step: 'tick' }, page);
		await applyDirective({ action: 'open' }, page);

		expect(page.navigate.mock.calls.map(([href]) => href)).toEqual([
			'/i/orders',
			'/i/orders/f/intake',
			'/i/orders/f/intake?step=tick',
			'/i/orders'
		]);
	});
});
