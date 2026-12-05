// The layout of a canvas: ELK's layered algorithm, left to right, run in a
// web worker so that a layout never blocks the page. ELK places the nodes,
// routes the edges around them and places the edge labels, so that a long
// edge does not run under a node and labels do not cover each other. A
// layout is cached per structure of a graph (its node ids and sizes, its
// edges and the length of their labels), so opening a canvas again, or a
// change of counts or diagnostics, lays nothing out again.

import type { ElkExtendedEdge, ElkNode } from 'elkjs/lib/elk-api.js';

export interface XY {
	x: number;
	y: number;
}

/** The way of an edge: its points from source to target, and the centre of its label. */
export interface Route {
	points: XY[];
	label?: XY;
}

export interface Layout {
	/** The top left corner of every node. */
	nodes: Record<string, XY>;
	routes: Record<string, Route>;
}

interface Sized {
	id: string;
	width?: number;
	height?: number;
}

interface Linked {
	id: string;
	source: string;
	target: string;
	/** The text of the edge's label, for its size. */
	label?: string;
}

/** The options of the layout: layered, left to right, orthogonal edges with room for labels. */
export const LAYOUT_OPTIONS: Record<string, string> = {
	'elk.algorithm': 'layered',
	'elk.direction': 'RIGHT',
	'elk.edgeRouting': 'ORTHOGONAL',
	'elk.spacing.nodeNode': '36',
	'elk.spacing.edgeNode': '24',
	'elk.spacing.edgeEdge': '14',
	'elk.spacing.edgeLabel': '4',
	'elk.layered.spacing.nodeNodeBetweenLayers': '44',
	'elk.layered.spacing.edgeNodeBetweenLayers': '14',
	'elk.layered.nodePlacement.strategy': 'BRANDES_KOEPF',
	'elk.layered.considerModelOrder.strategy': 'NODES_AND_EDGES',
	'elk.edgeLabels.placement': 'CENTER'
};

/** About the size of a label in the canvas: a small monospace line. */
export function labelSize(text: string): { width: number; height: number } {
	return { width: Math.min(text.length, 40) * 6.6 + 14, height: 20 };
}

/** A key of what decides a layout: the same key, the same layout. */
export function layoutKey(nodes: readonly Sized[], edges: readonly Linked[]): string {
	const n = nodes.map((node) => `${node.id}:${node.width ?? 0}x${node.height ?? 0}`).join('|');
	const e = edges.map((edge) => `${edge.id}:${edge.source}>${edge.target}:${edge.label?.length ?? 0}`).join('|');
	return `${n}#${e}`;
}

/** The graph ELK lays out, from the nodes and edges of a canvas. */
export function elkGraph(nodes: readonly Sized[], edges: readonly Linked[]): ElkNode {
	return {
		id: 'root',
		layoutOptions: LAYOUT_OPTIONS,
		children: nodes.map((node) => ({ id: node.id, width: node.width ?? 200, height: node.height ?? 80 })),
		edges: edges.map((edge): ElkExtendedEdge => {
			const elk: ElkExtendedEdge = { id: edge.id, sources: [edge.source], targets: [edge.target] };
			if (edge.label) elk.labels = [{ id: `${edge.id}:label`, text: edge.label, ...labelSize(edge.label) }];
			return elk;
		})
	};
}

/** The places of the nodes, the routes of the edges and their labels, from ELK's answer. */
export function layoutOf(laidOut: ElkNode): Layout {
	const nodes: Record<string, XY> = {};
	for (const child of laidOut.children ?? []) {
		nodes[child.id] = { x: child.x ?? 0, y: child.y ?? 0 };
	}
	const routes: Record<string, Route> = {};
	for (const edge of laidOut.edges ?? []) {
		const section = edge.sections?.[0];
		if (!section) continue;
		const route: Route = { points: [section.startPoint, ...(section.bendPoints ?? []), section.endPoint] };
		const label = edge.labels?.[0];
		if (label && label.x !== undefined && label.y !== undefined) {
			route.label = { x: label.x + (label.width ?? 0) / 2, y: label.y + (label.height ?? 0) / 2 };
		}
		routes[edge.id] = route;
	}
	return { nodes, routes };
}

/** The nodes, each at its place; a node without one keeps its own. */
export function placed<T extends { id: string; position: XY }>(nodes: readonly T[], layout: Layout): T[] {
	return nodes.map((node) => {
		const position = layout.nodes[node.id];
		return position ? { ...node, position } : node;
	});
}

/** The edges, each with its route in its data. */
export function routed<T extends { id: string; data?: Record<string, unknown> }>(edges: readonly T[], layout: Layout): T[] {
	return edges.map((edge) => {
		const route = layout.routes[edge.id];
		return route ? { ...edge, data: { ...edge.data, route } } : edge;
	});
}

/**
 * The SVG path along a route: straight segments with rounded corners. Answers
 * the path and the middle of the route, where a label without a place goes.
 */
export function routePath(points: readonly XY[], radius = 8): { path: string; middle: XY } {
	const first = points[0];
	if (!first) return { path: '', middle: { x: 0, y: 0 } };
	let path = `M${first.x},${first.y}`;
	for (let i = 1; i < points.length; i++) {
		const point = points[i]!;
		const next = points[i + 1];
		if (!next) {
			path += ` L${point.x},${point.y}`;
			break;
		}
		const previous = points[i - 1]!;
		const before = Math.min(radius, distance(previous, point) / 2);
		const after = Math.min(radius, distance(point, next) / 2);
		const a = toward(point, previous, before);
		const b = toward(point, next, after);
		path += ` L${a.x},${a.y} Q${point.x},${point.y} ${b.x},${b.y}`;
	}
	return { path, middle: middleOf(points) };
}

function distance(a: XY, b: XY): number {
	return Math.hypot(b.x - a.x, b.y - a.y);
}

function toward(from: XY, to: XY, length: number): XY {
	const d = distance(from, to);
	if (d === 0) return from;
	return { x: round(from.x + ((to.x - from.x) * length) / d), y: round(from.y + ((to.y - from.y) * length) / d) };
}

function round(value: number): number {
	return Math.round(value * 100) / 100;
}

/** The point halfway along a route. */
function middleOf(points: readonly XY[]): XY {
	let total = 0;
	for (let i = 1; i < points.length; i++) total += distance(points[i - 1]!, points[i]!);
	let left = total / 2;
	for (let i = 1; i < points.length; i++) {
		const length = distance(points[i - 1]!, points[i]!);
		if (left <= length) return toward(points[i - 1]!, points[i]!, left);
		left -= length;
	}
	return points[points.length - 1] ?? { x: 0, y: 0 };
}

/** What lays a graph out: the worker in the page, a stand-in in a test. */
export interface LayoutEngine {
	layout(graph: ElkNode): Promise<ElkNode>;
}

/** Lays out once per structure; a second ask for the same structure gets the same answer. */
export class LayoutCache {
	readonly #engine: LayoutEngine;
	readonly #cache = new Map<string, Promise<Layout>>();
	readonly #limit: number;

	constructor(engine: LayoutEngine, limit = 64) {
		this.#engine = engine;
		this.#limit = limit;
	}

	layout(nodes: readonly Sized[], edges: readonly Linked[]): Promise<Layout> {
		const key = layoutKey(nodes, edges);
		const known = this.#cache.get(key);
		if (known) return known;
		const pending = this.#engine.layout(elkGraph(nodes, edges)).then(layoutOf);
		// A layout that failed is not kept: the next ask tries again.
		pending.catch(() => this.#cache.delete(key));
		this.#cache.set(key, pending);
		while (this.#cache.size > this.#limit) {
			const oldest = this.#cache.keys().next().value;
			if (oldest === undefined) break;
			this.#cache.delete(oldest);
		}
		return pending;
	}

	/** Whether a layout of this structure is known (or on its way). */
	has(nodes: readonly Sized[], edges: readonly Linked[]): boolean {
		return this.#cache.has(layoutKey(nodes, edges));
	}
}

interface WorkerAnswer {
	id: number;
	graph?: ElkNode;
	error?: string;
}

/** The engine of the page: one worker, made when the first layout is asked for. */
export function workerEngine(): LayoutEngine {
	let worker: Worker | undefined;
	let next = 0;
	const waiting = new Map<number, { resolve: (graph: ElkNode) => void; reject: (error: Error) => void }>();

	function start(): Worker {
		const made = new Worker(new URL('./layout.worker.ts', import.meta.url), { type: 'module' });
		made.addEventListener('message', (event: MessageEvent<WorkerAnswer>) => {
			const { id, graph, error } = event.data;
			const call = waiting.get(id);
			if (!call) return;
			waiting.delete(id);
			if (graph) call.resolve(graph);
			else call.reject(new Error(error ?? 'The layout failed'));
		});
		made.addEventListener('error', (event) => {
			// A worker that cannot run fails every layout it holds; the next one starts a new worker.
			for (const call of waiting.values()) call.reject(new Error(event.message || 'The layout worker failed'));
			waiting.clear();
			made.terminate();
			if (worker === made) worker = undefined;
		});
		return made;
	}

	return {
		layout(graph) {
			worker ??= start();
			const id = ++next;
			const running = worker;
			return new Promise((resolve, reject) => {
				waiting.set(id, { resolve, reject });
				running.postMessage({ id, graph });
			});
		}
	};
}
