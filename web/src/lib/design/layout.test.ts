import { describe, expect, it, vi } from 'vitest';
import type { ElkNode } from 'elkjs/lib/elk-api.js';
import { elkGraph, LayoutCache, layoutKey, layoutOf, placed, routed, routePath, type LayoutEngine } from './layout.ts';

const nodes = [
	{ id: 'a', width: 100, height: 40, position: { x: 0, y: 0 } },
	{ id: 'b', width: 100, height: 40, position: { x: 0, y: 0 } }
];
const edges = [{ id: 'a->b', source: 'a', target: 'b', label: 'when x', data: { kind: 'branch' } }];

/** An engine that lays nodes out in a row, as ELK would answer. */
function rowEngine(): LayoutEngine & { calls: number } {
	const engine = {
		calls: 0,
		async layout(graph: ElkNode): Promise<ElkNode> {
			engine.calls += 1;
			return {
				...graph,
				children: (graph.children ?? []).map((child, i) => ({ ...child, x: i * 200, y: 10 })),
				edges: (graph.edges ?? []).map((edge) => ({
					...edge,
					sections: [{ id: 's', startPoint: { x: 100, y: 30 }, bendPoints: [{ x: 150, y: 30 }], endPoint: { x: 200, y: 30 } }],
					labels: edge.labels?.map((label) => ({ ...label, x: 120, y: 10 }))
				}))
			} as ElkNode;
		}
	};
	return engine;
}

describe('the graph ELK lays out', () => {
	it('is layered, left to right, with the sizes of the nodes and room for the labels of the edges', () => {
		const graph = elkGraph(nodes, edges);

		expect(graph.layoutOptions).toMatchObject({ 'elk.algorithm': 'layered', 'elk.direction': 'RIGHT' });
		expect(graph.children).toEqual([
			{ id: 'a', width: 100, height: 40 },
			{ id: 'b', width: 100, height: 40 }
		]);
		expect(graph.edges?.[0]).toMatchObject({ id: 'a->b', sources: ['a'], targets: ['b'] });
		expect(graph.edges?.[0]?.labels?.[0]).toMatchObject({ text: 'when x' });
		expect(graph.edges?.[0]?.labels?.[0]?.width).toBeGreaterThan(40);
	});

	it('gives places to nodes and routes to edges, with the centre of each label', async () => {
		const laidOut = await rowEngine().layout(elkGraph(nodes, edges));
		const layout = layoutOf(laidOut);
		const width = elkGraph(nodes, edges).edges?.[0]?.labels?.[0]?.width ?? 0;

		expect(placed(nodes, layout).map((node) => node.position)).toEqual([
			{ x: 0, y: 10 },
			{ x: 200, y: 10 }
		]);
		const [edge] = routed(edges, layout);
		expect(edge?.data).toMatchObject({ kind: 'branch', route: { points: [{ x: 100, y: 30 }, { x: 150, y: 30 }, { x: 200, y: 30 }] } });
		expect((edge?.data as { route?: unknown }).route).toMatchObject({ label: { x: 120 + width / 2, y: 20 } });
	});
});

describe('the cache of layouts', () => {
	it('lays a structure out once, whatever the data of its nodes', async () => {
		const engine = rowEngine();
		const cache = new LayoutCache(engine);

		const first = await cache.layout(nodes, edges);
		const again = await cache.layout(
			nodes.map((node) => ({ ...node, data: { counts: 5 } })),
			edges.map((edge) => ({ ...edge, data: { kind: 'next' } }))
		);

		expect(engine.calls).toBe(1);
		expect(again).toBe(first);
		expect(cache.has(nodes, edges)).toBe(true);
	});

	it('lays out again when the structure changes: another node, edge, size or label length', async () => {
		const engine = rowEngine();
		const cache = new LayoutCache(engine);

		await cache.layout(nodes, edges);
		await cache.layout([...nodes, { id: 'c', width: 100, height: 40, position: { x: 0, y: 0 } }], edges);
		await cache.layout(nodes, []);
		await cache.layout(nodes, [{ ...edges[0]!, label: 'when a longer condition' }]);

		expect(engine.calls).toBe(4);
		expect(layoutKey(nodes, edges)).not.toBe(layoutKey(nodes, []));
	});

	it('forgets a layout that failed, so that the next ask tries again', async () => {
		const engine: LayoutEngine = { layout: vi.fn().mockRejectedValueOnce(new Error('worker died')).mockImplementation(rowEngine().layout) };
		const cache = new LayoutCache(engine);

		await expect(cache.layout(nodes, edges)).rejects.toThrow('worker died');
		await expect(cache.layout(nodes, edges)).resolves.toMatchObject({ nodes: { a: { x: 0, y: 10 } } });
	});

	it('keeps at most its limit of layouts', async () => {
		const cache = new LayoutCache(rowEngine(), 2);
		const one = (id: string) => [{ id, width: 1, height: 1 }];

		await cache.layout(one('a'), []);
		await cache.layout(one('b'), []);
		await cache.layout(one('c'), []);

		expect(cache.has(one('a'), [])).toBe(false);
		expect(cache.has(one('c'), [])).toBe(true);
	});
});

describe('the path of a route', () => {
	it('draws straight segments with rounded corners and finds the middle', () => {
		const { path, middle } = routePath([
			{ x: 0, y: 0 },
			{ x: 100, y: 0 },
			{ x: 100, y: 100 }
		]);

		expect(path).toBe('M0,0 L92,0 Q100,0 100,8 L100,100');
		expect(middle).toEqual({ x: 100, y: 0 });
	});

	it('draws a straight route as one segment', () => {
		expect(
			routePath([
				{ x: 0, y: 5 },
				{ x: 50, y: 5 }
			])
		).toEqual({ path: 'M0,5 L50,5', middle: { x: 25, y: 5 } });
	});
});
