import { describe, expect, it } from 'vitest';
import type { Changes, Draft, Graph } from '../api/types.ts';
import { changeCount, contentOf, shownOf } from './shown.ts';
import { hrefOf, modeOf, subjectOf, viewOf } from './view.ts';

const query = (text: string) => new URLSearchParams(text);

describe('the view in the URL', () => {
	it('reads the canvas, the selection, the tab and the revision', () => {
		expect(viewOf({ id: 'orders' }, query(''))).toEqual({ id: 'orders', tab: 'config' });
		expect(viewOf({ id: 'orders' }, query('select=intake&tab=notes&rev=3'))).toEqual({
			id: 'orders',
			select: 'intake',
			tab: 'notes',
			rev: '3'
		});
		expect(viewOf({ id: 'orders', flow: 'intake' }, query('step=tick&rev=draft'))).toEqual({
			id: 'orders',
			flow: 'intake',
			step: 'tick',
			tab: 'config',
			rev: 'draft'
		});
	});

	it('ignores what it cannot mean: a tab it does not know, a revision that is not one, a step on the integration canvas', () => {
		expect(viewOf({ id: 'orders' }, query('tab=trace&rev=0&step=tick'))).toEqual({ id: 'orders', tab: 'config' });
		expect(viewOf({ id: 'orders', flow: 'intake' }, query('select=review&rev=v2'))).toEqual({
			id: 'orders',
			flow: 'intake',
			tab: 'config'
		});
	});

	it('writes a URL that reads back as the same view, defaults left out', () => {
		const views = [
			{ id: 'orders', tab: 'config' as const },
			{ id: 'orders', select: 'intake', tab: 'stats' as const, rev: '2' },
			{ id: 'orders', flow: 'intake', step: 'tick', tab: 'version' as const, rev: 'draft' },
			{ id: 'orders', flow: 'fulfil', step: 'ask-price', tab: 'config' as const, mode: 'trace' as const, trace: 'abc_-1' }
		];
		expect(views.map(hrefOf)).toEqual([
			'/i/orders',
			'/i/orders?select=intake&tab=stats&rev=2',
			'/i/orders/f/intake?step=tick&tab=version&rev=draft',
			'/i/orders/f/fulfil?step=ask-price&mode=trace&trace=abc_-1'
		]);
		for (const view of views) {
			const url = new URL(hrefOf(view), 'http://x');
			const [, , id, , flow] = url.pathname.split('/');
			expect(viewOf({ id, flow }, url.searchParams)).toEqual(view);
		}
	});

	it('reads Trace mode and the execution selected; anything else is Design mode', () => {
		expect(viewOf({ id: 'orders' }, query('mode=trace&trace=t1'))).toEqual({ id: 'orders', tab: 'config', mode: 'trace', trace: 't1' });
		expect(viewOf({ id: 'orders' }, query('mode=other'))).toEqual({ id: 'orders', tab: 'config' });
		expect(viewOf({ id: 'orders' }, query(`trace=${'x'.repeat(201)}`))).toEqual({ id: 'orders', tab: 'config' });
		expect(modeOf({ mode: 'trace' })).toBe('trace');
		expect(modeOf({})).toBe('design');
	});

	it('escapes what goes into the path', () => {
		expect(hrefOf({ id: 'orders', flow: 'a/b c', tab: 'config' })).toBe('/i/orders/f/a%2Fb%20c');
	});

	it('says what the sidebar is about', () => {
		expect(subjectOf({ id: 'o', tab: 'config' })).toEqual({ kind: 'integration' });
		expect(subjectOf({ id: 'o', select: 'intake', tab: 'config' })).toEqual({ kind: 'flow', flow: 'intake' });
		expect(subjectOf({ id: 'o', flow: 'intake', tab: 'config' })).toEqual({ kind: 'flow', flow: 'intake' });
		expect(subjectOf({ id: 'o', flow: 'intake', step: 'tick', tab: 'config' })).toEqual({ kind: 'step', flow: 'intake', step: 'tick' });
	});
});

const graph = (name: string): Graph => ({ flows: [{ id: name, entry: true, steps: [] }], links: [] });
const noChanges: Changes = { flowsAdded: [], flowsRemoved: [], flowsChanged: [], steps: [] };

function draft(changes: Partial<Draft> = {}): Draft {
	return {
		baseVersion: 2,
		source: 'flow d {}',
		validation: { valid: true, diagnostics: [], checkedAt: '2026-12-05T12:00:00Z' },
		graph: graph('draft'),
		changes: noChanges,
		updatedAt: '2026-12-05T12:00:00Z',
		...changes
	};
}

describe('what is shown', () => {
	it('the draft when there is one, editable', () => {
		expect(shownOf({ draft: draft(), latest: 3 })).toEqual({ revision: 'draft', editable: true });
		expect(shownOf({ asked: 'draft', draft: draft(), latest: 3 })).toEqual({ revision: 'draft', editable: true });
	});

	it('else the latest version, editable: an edit makes a draft from it', () => {
		expect(shownOf({ latest: 3 })).toEqual({ revision: 3, editable: true, baseVersion: 3 });
		expect(shownOf({ asked: 'draft', latest: 3 })).toEqual({ revision: 3, editable: true, baseVersion: 3 });
	});

	it('an older version read-only, and any version read-only while there is a draft', () => {
		expect(shownOf({ asked: '1', latest: 3 })).toEqual({ revision: 1, editable: false });
		expect(shownOf({ asked: '3', draft: draft(), latest: 3 })).toEqual({ revision: 3, editable: false });
	});

	it('a draft that does not parse is shown, not editable through the canvas', () => {
		expect(shownOf({ draft: draft({ graph: undefined }), latest: 2 })).toEqual({ revision: 'draft', editable: false });
	});

	it('nothing before the versions are known', () => {
		expect(shownOf({})).toEqual({ revision: undefined, editable: false });
	});

	it('the content: the draft with its diagnostics and changes, or the graph of a version', () => {
		const versions: Record<number, { graph: Graph }> = { 2: { graph: graph('v2') } };
		const withProblem = draft({
			validation: { valid: false, diagnostics: [{ severity: 'error', code: 'c', message: 'm' }], checkedAt: 'x' }
		});

		const ofDraft = contentOf({ revision: 'draft', editable: true }, withProblem, (n) => versions[n]);
		expect(ofDraft.graph).toEqual(graph('draft'));
		expect(ofDraft.diagnostics).toHaveLength(1);
		expect(ofDraft.changes).toEqual(noChanges);

		// Without a graph, the canvas shows the version the draft is based on.
		expect(contentOf({ revision: 'draft', editable: false }, draft({ graph: undefined }), (n) => versions[n]).graph).toEqual(graph('v2'));

		expect(contentOf({ revision: 2, editable: false }, withProblem, (n) => versions[n])).toEqual({ graph: graph('v2'), diagnostics: [] });
		expect(contentOf({ revision: 9, editable: false }, undefined, (n) => versions[n])).toEqual({ diagnostics: [] });
	});

	it('counts the changes of a draft once each', () => {
		expect(changeCount(undefined)).toBe(0);
		expect(
			changeCount({
				flowsAdded: ['new'],
				flowsRemoved: ['old'],
				flowsChanged: ['intake', 'review'],
				steps: [
					{ flow: 'intake', step: 'tick', change: 'changed', options: ['period'] },
					{ flow: 'intake', step: 'amount', change: 'removed' },
					{ flow: 'new', step: 'a', change: 'added' }
				]
			})
		).toBe(5);
	});
});
