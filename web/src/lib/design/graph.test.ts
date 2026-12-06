import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import type { Changes, Diagnostic, FlowSummary, Graph } from '../api/types.ts';
import { describeDiagnostics, flowCanvas, integrationCanvas, NODE_SIZE, shorten } from './graph.ts';

// The recorded graph of examples/orders.dil: four flows, a router, two queues, a flow link, an error handler.
const ORDERS = JSON.parse(
	readFileSync(new URL('../../../../api/fixtures/factory-graph-orders.json', import.meta.url), 'utf8')
) as Graph;

function flow(id: string) {
	const found = ORDERS.flows.find((candidate) => candidate.id === id);
	if (!found) throw new Error(`no flow ${id}`);
	return found;
}

const noChanges: Changes = { flowsAdded: [], flowsRemoved: [], flowsChanged: [], steps: [] };

describe('the integration canvas', () => {
	it('has a node per flow and an edge per message path, named by kind and the URI of the sending step', () => {
		const { nodes, edges } = integrationCanvas({ graph: ORDERS });

		expect(nodes.map((node) => node.id)).toEqual(['intake', 'review', 'fulfil', 'price']);
		expect(nodes.every((node) => node.type === 'flow' && node.width === NODE_SIZE.flow.width)).toBe(true);
		expect(edges.map((edge) => [edge.source, edge.target, edge.data?.kind, edge.data?.uri])).toEqual([
			['intake', 'review', 'queue', 'queue:review'],
			['intake', 'fulfil', 'queue', 'queue:fulfil'],
			['review', 'fulfil', 'queue', 'queue:fulfil'],
			['fulfil', 'price', 'flowlink', 'flowlink']
		]);
		expect(edges[0]?.label).toBe('queue queue:review');
		// Ids are unique even for two paths between the same flows.
		expect(new Set(edges.map((edge) => edge.id)).size).toBe(4);
	});

	it('carries live counts, diagnostics per flow, the selection and the change marks', () => {
		const flows: FlowSummary[] = [
			{ id: 'intake', entry: true, state: 'started', counters: { processed: 12, failed: 1, inFlight: 0 } }
		];
		const diagnostics: Diagnostic[] = [
			{ severity: 'error', code: 'unknown-option', message: 'x', flow: 'fulfil', step: 'done', option: 'level' },
			{ severity: 'warning', code: 'w', message: 'y', flow: 'fulfil', step: 'next' },
			{ severity: 'error', code: 'syntax-error', message: 'z' }
		];
		const changes: Changes = { ...noChanges, flowsAdded: ['price'], flowsChanged: ['intake'] };

		const { nodes } = integrationCanvas({ graph: ORDERS, flows, diagnostics, changes, selected: 'review' });
		const byId = Object.fromEntries(nodes.map((node) => [node.id, node]));

		expect(byId.intake?.data.counters).toEqual({ processed: 12, failed: 1, inFlight: 0 });
		expect(byId.review?.data.counters).toBeUndefined();
		expect(byId.fulfil?.data.diagnostics).toEqual({ errors: 1, warnings: 1 });
		expect(byId.intake?.data.diagnostics).toEqual({ errors: 0, warnings: 0 });
		expect(byId.review?.selected).toBe(true);
		expect(byId.intake?.selected).toBe(false);
		expect(byId.price?.data.change).toBe('added');
		expect(byId.intake?.data.change).toBe('changed');
		expect(byId.review?.data.change).toBeUndefined();
		expect(byId.intake?.ariaLabel).toBe('Flow intake, Order intake, entry flow, 7 steps, changed');
		expect(byId.fulfil?.ariaLabel).toContain('1 error, 1 warning');
	});

	it('leaves out a path to a flow the graph does not have', () => {
		const graph: Graph = { ...ORDERS, links: [...ORDERS.links, { from: 'intake', step: 'x', to: 'gone', kind: 'queue' }] };

		expect(integrationCanvas({ graph }).edges).toHaveLength(4);
	});
});

describe('the flow canvas', () => {
	it('has a node per step, error handlers included, and an edge per link', () => {
		const { nodes, edges } = flowCanvas({ flow: flow('intake') });

		expect(nodes.map((node) => node.id)).toEqual(['tick', 'amount', 'make-order', 'by-amount', 'to-review', 'to-fulfil', 'retry']);
		expect(nodes.find((node) => node.id === 'retry')?.data.step.kind).toBe('error');
		expect(edges.map((edge) => `${edge.source}>${edge.target}:${edge.data?.kind}`)).toEqual([
			'tick>amount:next',
			'amount>make-order:next',
			'make-order>by-amount:next',
			'by-amount>to-review:branch',
			'by-amount>to-fulfil:branch'
		]);
	});

	it('labels a branch with its rule and a short form of its condition, the whole condition kept for the hover', () => {
		const { edges } = flowCanvas({ flow: flow('intake') });
		const when = edges.find((edge) => edge.target === 'to-review');
		const otherwise = edges.find((edge) => edge.target === 'to-fulfil');

		expect(when?.data).toMatchObject({ kind: 'branch', rule: 'when', condition: 'simple ${header.amount} > 50', short: '${header.amount} > 50' });
		expect(when?.label).toBe('when ${header.amount} > 50');
		expect(otherwise?.data).toEqual({ kind: 'branch', rule: 'otherwise' });
		expect(otherwise?.label).toBe('otherwise');
		// A plain link has no words.
		expect(edges[0]?.label).toBeUndefined();
	});

	it('labels error and compensation links with their kind', () => {
		const handled = {
			...flow('intake'),
			steps: [
				{ id: 'catch', kind: 'error' as const, function: 'failedexchange', uri: 'failedexchange', options: {}, links: [{ target: 'log', kind: 'error' as const }] },
				{ id: 'log', kind: 'sink' as const, function: 'log', uri: 'log', options: {}, links: [{ target: 'undo', kind: 'compensate' as const }] },
				{ id: 'undo', kind: 'sink' as const, function: 'log', uri: 'log', options: {}, links: [] }
			]
		};

		const { edges } = flowCanvas({ flow: handled });

		expect(edges.map((edge) => [edge.data?.kind, edge.label])).toEqual([
			['error', 'error'],
			['compensate', 'compensate']
		]);
	});

	it('marks changed and added steps, with the options that changed; every step of an added flow is added', () => {
		const changes: Changes = {
			...noChanges,
			flowsChanged: ['intake'],
			steps: [
				{ flow: 'intake', step: 'tick', change: 'changed', options: ['period'] },
				{ flow: 'intake', step: 'amount', change: 'added' },
				{ flow: 'review', step: 'approve', change: 'changed', options: ['value'] }
			]
		};

		const { nodes } = flowCanvas({ flow: flow('intake'), changes });
		const byId = Object.fromEntries(nodes.map((node) => [node.id, node.data]));
		expect(byId.tick).toMatchObject({ change: 'changed', changedOptions: ['period'] });
		expect(byId.amount?.change).toBe('added');
		expect(byId['make-order']?.change).toBeUndefined();

		const added = flowCanvas({ flow: flow('price'), changes: { ...noChanges, flowsAdded: ['price'] } });
		expect(added.nodes.every((node) => node.data.change === 'added')).toBe(true);
	});

	it('counts the diagnostics of each step and marks the selected one', () => {
		const diagnostics: Diagnostic[] = [
			{ severity: 'error', code: 'unknown-option', message: 'a', flow: 'fulfil', step: 'done', option: 'level' },
			{ severity: 'error', code: 'unknown-option', message: 'b', flow: 'review', step: 'done' }
		];

		const { nodes } = flowCanvas({ flow: flow('fulfil'), diagnostics, selected: 'done' });
		const done = nodes.find((node) => node.id === 'done');

		expect(done?.data.diagnostics).toEqual({ errors: 1, warnings: 0 });
		expect(done?.selected).toBe(true);
		expect(done?.ariaLabel).toBe('Step done, Sink, log, 1 error');
	});
});

describe('words', () => {
	it('shortens a long condition on one line', () => {
		expect(shorten('${header.amount} > 50')).toBe('${header.amount} > 50');
		expect(shorten('a   very\nlong condition that goes on and on', 20)).toBe('a very long conditi…');
	});

	it('describes a count of diagnostics', () => {
		expect(describeDiagnostics({ errors: 0, warnings: 0 })).toBe('');
		expect(describeDiagnostics({ errors: 2, warnings: 1 })).toBe('2 errors, 1 warning');
	});
});
