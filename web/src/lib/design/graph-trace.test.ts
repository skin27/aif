import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import type { Graph } from '../api/types.ts';
import { failedOrder, reviewedOrder } from '../trace/fixtures.ts';
import { flowPath, pathTransitions, stepPath, takenFlowLinks, takenStepLinks } from '../trace/path.ts';
import { flowCanvas, integrationCanvas, NODE_SIZE } from './graph.ts';

// The recorded graph of examples/orders.dil.
const ORDERS = JSON.parse(
	readFileSync(new URL('../../../../api/fixtures/factory-graph-orders.json', import.meta.url), 'utf8')
) as Graph;

function flow(id: string) {
	const found = ORDERS.flows.find((candidate) => candidate.id === id);
	if (!found) throw new Error(`no flow ${id}`);
	return found;
}

describe('lighting the path of an execution', () => {
	const path = pathTransitions(failedOrder());

	it('on the integration canvas: the flows it went through, with how; the others dim; edges along it lit', () => {
		const { nodes, edges } = integrationCanvas({ graph: ORDERS, lit: flowPath(path), taken: takenFlowLinks(path, ORDERS.links) });
		const byId = new Map(nodes.map((node) => [node.id, node]));
		expect(nodes.every((node) => node.data.tracing === true && node.height === NODE_SIZE.flowTrace.height)).toBe(true);
		expect(byId.get('intake')?.data.lit).toMatchObject({ outcome: 'ok' });
		expect(byId.get('fulfil')?.data.lit).toMatchObject({ outcome: 'failed', error: expect.stringContaining('not a number') });
		expect(byId.get('review')?.data.lit).toBeUndefined();
		expect(byId.get('review')?.ariaLabel).toContain('not on the path of the execution');
		expect(byId.get('fulfil')?.ariaLabel).toContain('the execution failed');
		expect(edges.filter((edge) => edge.data?.lit).map((edge) => `${edge.source}>${edge.target}`)).toEqual(['intake>fulfil', 'fulfil>price']);
	});

	it('on a flow canvas: the steps, a failed one marked with its error and time', () => {
		const { nodes, edges } = flowCanvas({ flow: flow('fulfil'), lit: stepPath(path, 'fulfil'), taken: takenStepLinks(path, 'fulfil', flow('fulfil').steps) });
		const byId = new Map(nodes.map((node) => [node.id, node]));
		expect(byId.get('ask-price')?.data.lit).toMatchObject({ outcome: 'failed', durationMs: 5 });
		expect(byId.get('ask-price')?.ariaLabel).toContain('the execution failed after 5 ms: flowlink price: step total');
		expect(byId.get('done')?.data.lit).toBeUndefined();
		expect(byId.get('done')?.data.tracing).toBe(true);
		expect(byId.get('done')?.height).toBe(NODE_SIZE.stepTrace.height);
		expect(edges.filter((edge) => edge.data?.lit).map((edge) => edge.id)).toEqual(['next->ask-price#0']);
	});

	it("an order that went intake -> review -> fulfil leaves examples/orders.dil's intake -> fulfil edge dark", () => {
		const order = pathTransitions(reviewedOrder());
		const { nodes, edges } = integrationCanvas({ graph: ORDERS, lit: flowPath(order), taken: takenFlowLinks(order, ORDERS.links) });
		expect(nodes.filter((node) => node.data.lit).map((node) => node.id).sort()).toEqual(['fulfil', 'intake', 'price', 'review']);
		expect(edges.filter((edge) => edge.data?.lit).map((edge) => `${edge.source}>${edge.target}`)).toEqual(['intake>review', 'review>fulfil', 'fulfil>price']);
		const intake = flowCanvas({ flow: flow('intake'), lit: stepPath(order, 'intake'), taken: takenStepLinks(order, 'intake', flow('intake').steps) });
		expect(intake.edges.filter((edge) => edge.data?.lit).map((edge) => edge.id)).toContain('by-amount->to-review#0');
		expect(intake.edges.filter((edge) => edge.data?.lit).map((edge) => edge.id)).not.toContain('by-amount->to-fulfil#1');
	});

	it('with no execution selected, Trace mode lights nothing and dims nothing yet', () => {
		const { nodes } = flowCanvas({ flow: flow('fulfil'), lit: new Map() });
		// The nodes already have the size of Trace mode: selecting an execution moves nothing.
		expect(nodes.every((node) => node.data.tracing === undefined && node.height === NODE_SIZE.stepTrace.height)).toBe(true);
	});

	it('in Design mode, nothing is lit and the nodes keep their size', () => {
		const { nodes } = flowCanvas({ flow: flow('fulfil') });
		expect(nodes.every((node) => node.data.tracing === undefined && node.height === NODE_SIZE.step.height)).toBe(true);
	});
});
