import { describe, expect, it } from 'vitest';
import { summaryOf } from '../testing.ts';
import { UiStore, type UrlMirror } from './ui.svelte.ts';

/** An address bar: the query it holds, and every write it was given. */
function fakeMirror(search = '') {
	const writes: string[] = [];
	const mirror: UrlMirror & { search: string; writes: string[] } = {
		search,
		writes,
		read() {
			return new URLSearchParams(this.search);
		},
		write(query) {
			this.search = query.toString();
			writes.push(this.search);
		}
	};
	return mirror;
}

const fleet = [
	summaryOf('orders', { name: 'Orders intake', state: 'running' }),
	summaryOf('edi-inbound', { name: 'EDI inbound', state: 'failed' }),
	summaryOf('ledger-sync', { name: 'Ledger sync', state: 'degraded' }),
	summaryOf('invoices', { name: 'Invoice export', state: 'stopped', desiredState: 'stopped' })
];

function shown(ui: UiStore): string[] {
	return ui.filter(fleet).map((summary) => summary.id);
}

describe('the filter', () => {
	it('shows everything when it is empty', () => {
		const ui = new UiStore();

		expect(ui.active).toBe(false);
		expect(shown(ui)).toEqual(['orders', 'edi-inbound', 'ledger-sync', 'invoices']);
	});

	it('matches text in the name or the id, whatever the case', () => {
		const ui = new UiStore();

		ui.query = 'INTAKE';
		expect(shown(ui)).toEqual(['orders']);

		ui.query = 'ledger-s';
		expect(shown(ui)).toEqual(['ledger-sync']);

		ui.query = 'in';
		expect(shown(ui)).toEqual(['orders', 'edi-inbound', 'invoices']);
		expect(ui.active).toBe(true);
	});

	it('wants every word, each in the name or the id', () => {
		const ui = new UiStore();

		ui.query = '  edi   inbound ';
		expect(shown(ui)).toEqual(['edi-inbound']);

		ui.query = 'orders export';
		expect(shown(ui)).toEqual([]);
	});

	it('is not active for a query of spaces', () => {
		const ui = new UiStore();

		ui.query = '   ';

		expect(ui.active).toBe(false);
		expect(shown(ui)).toHaveLength(4);
	});

	it('matches any of the chosen states', () => {
		const ui = new UiStore();

		ui.toggleState('failed');
		expect(shown(ui)).toEqual(['edi-inbound']);

		ui.toggleState('degraded');
		expect(shown(ui)).toEqual(['edi-inbound', 'ledger-sync']);
		expect(ui.hasState('degraded')).toBe(true);

		ui.toggleState('failed');
		expect(shown(ui)).toEqual(['ledger-sync']);
		expect(ui.hasState('failed')).toBe(false);
	});

	it('combines text and states', () => {
		const ui = new UiStore();

		ui.query = 'in';
		ui.states = ['stopped', 'running'];

		expect(shown(ui)).toEqual(['orders', 'invoices']);
	});

	it('keeps the states in one order, each once', () => {
		const ui = new UiStore();

		ui.states = ['stopped', 'failed', 'stopped'];

		expect(ui.states).toEqual(['failed', 'stopped']);
	});

	it('shows everything again after clear', () => {
		const ui = new UiStore();
		ui.query = 'orders';
		ui.toggleState('failed');

		ui.clear();

		expect(ui.query).toBe('');
		expect(ui.states).toEqual([]);
		expect(ui.active).toBe(false);
	});
});

describe('the URL', () => {
	it('gives the filter at the start', () => {
		const ui = new UiStore(fakeMirror('q=led&state=degraded,failed'));

		expect(ui.query).toBe('led');
		expect(ui.states).toEqual(['failed', 'degraded']);
		expect(shown(ui)).toEqual(['ledger-sync']);
	});

	it('is not written by reading it', () => {
		const mirror = fakeMirror('q=led');

		new UiStore(mirror);

		expect(mirror.writes).toEqual([]);
	});

	it('ignores states that do not exist', () => {
		const ui = new UiStore(fakeMirror('state=failed,exploded,,RUNNING'));

		expect(ui.states).toEqual(['failed']);
	});

	it('follows the query', () => {
		const mirror = fakeMirror();
		const ui = new UiStore(mirror);

		ui.query = 'orders';
		expect(mirror.search).toBe('q=orders');

		ui.query = '';
		expect(mirror.search).toBe('');
	});

	it('follows the states', () => {
		const mirror = fakeMirror();
		const ui = new UiStore(mirror);

		ui.toggleState('degraded');
		ui.toggleState('failed');
		expect(mirror.search).toBe('state=failed%2Cdegraded');
		expect(new URLSearchParams(mirror.search).get('state')).toBe('failed,degraded');

		ui.states = [];
		expect(mirror.search).toBe('');
	});

	it('holds the trimmed query, and a link with it reproduces the view', () => {
		const mirror = fakeMirror();
		const ui = new UiStore(mirror);
		ui.query = ' edi inbound ';
		ui.toggleState('failed');

		const again = new UiStore(fakeMirror(mirror.search));

		expect(new URLSearchParams(mirror.search).get('q')).toBe('edi inbound');
		expect(shown(again)).toEqual(shown(ui));
		expect(again.states).toEqual(['failed']);
	});

	it('keeps parameters that are not the filter', () => {
		const mirror = fakeMirror('trace=1&q=a');
		const ui = new UiStore(mirror);

		ui.query = 'b';
		expect(mirror.search).toBe('trace=1&q=b');

		ui.clear();
		expect(mirror.search).toBe('trace=1');
	});

	it('is not written when nothing changed', () => {
		const mirror = fakeMirror('q=a&state=failed');
		const ui = new UiStore(mirror);

		ui.query = 'a';
		ui.states = ['failed'];

		expect(mirror.writes).toEqual([]);
	});

	it('is taken again after back, forward or a link', () => {
		const mirror = fakeMirror('q=orders');
		const ui = new UiStore(mirror);

		mirror.search = 'state=stopped';
		ui.syncFromUrl();

		expect(ui.query).toBe('');
		expect(ui.states).toEqual(['stopped']);
		expect(mirror.writes).toEqual([]);
	});

	it('does not take a space away that is being typed', () => {
		const mirror = fakeMirror();
		const ui = new UiStore(mirror);
		ui.query = 'edi ';

		ui.syncFromUrl();

		expect(ui.query).toBe('edi ');
	});
});
