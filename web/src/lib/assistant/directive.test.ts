import { describe, expect, it, vi } from 'vitest';
import { UiStore } from '../stores/ui.svelte.ts';
import { applyDirective, directiveLabel } from './directive.ts';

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

	it('filterTiles writes no filter when the way to the main view was refused', async () => {
		const ui = new UiStore();
		const navigate = vi.fn(async () => {}); // the user chose to stay
		await applyDirective({ action: 'filterTiles', filter: { states: ['failed'] } }, { ui, where: () => '/i/orders', navigate });

		expect(navigate).toHaveBeenCalledWith('/');
		expect(ui.active).toBe(false);
	});

	it('says what it does, for the button that offers it', () => {
		expect(directiveLabel({ action: 'filterTiles', filter: { states: ['failed'] } })).toBe('Show failed integrations');
		expect(directiveLabel({ action: 'filterTiles', filter: { states: ['failed', 'degraded'] } })).toBe('Show failed or degraded integrations');
		expect(directiveLabel({ action: 'filterTiles', filter: { query: 'edi' } })).toBe('Show integrations matching “edi”');
		expect(directiveLabel({ action: 'filterTiles', filter: {} })).toBe('Show every integration');
		const name = (id: string) => (id === 'orders' ? 'Orders intake' : undefined);
		expect(directiveLabel({ action: 'open', integration: 'orders' }, name)).toBe('Open Orders intake');
		expect(directiveLabel({ action: 'open', integration: 'orders', flow: 'intake' }, name)).toBe('Open the flow intake of Orders intake');
		expect(directiveLabel({ action: 'open', integration: 'x', flow: 'f', step: 's' })).toBe('Open the step s of f in x');
	});
});
