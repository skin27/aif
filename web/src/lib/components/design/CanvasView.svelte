<script module lang="ts">
	import type { Edge, EdgeTypes, Node, NodeTypes } from '@xyflow/svelte';

	export interface CanvasProps<N extends Node, E extends Edge> {
		/** The nodes to draw; their positions come from the layout. */
		nodes: N[];
		edges: E[];
		nodeTypes: NodeTypes;
		edgeTypes: EdgeTypes;
		/** What the canvas is, for assistive technology. */
		label: string;
		/** A node was clicked or chosen with the keyboard; `undefined` for the empty pane. */
		onselect: (id: string | undefined) => void;
		/** Drill into a node: a double click, or zooming in past the threshold over it. */
		ondrill?: (id: string) => void;
		/** Zooming out past the lower threshold. */
		onleave?: () => void;
		/** A value that changes when the canvas's area is resized on purpose (an inspector opens): the nodes are fitted again then, and only then. */
		refit?: unknown;
		testid?: string;
	}
</script>

<script lang="ts" generics="N extends Node, E extends Edge">
	import { Background, Controls, SvelteFlow, useSvelteFlow, type Viewport } from '@xyflow/svelte';
	import '@xyflow/svelte/dist/base.css';
	import { layoutKey, placed, routed } from '#lib/design/layout.ts';
	import { getLayouts } from '#lib/stores/context.ts';

	let { nodes, edges, nodeTypes, edgeTypes, label, onselect, ondrill, onleave, refit, testid }: CanvasProps<N, E> =
		$props();

	const flow = useSvelteFlow();
	const layouts = getLayouts();

	// A drill waits for its animation. When the user goes elsewhere meanwhile
	// (this canvas is gone, or another path is open), it does not pull them
	// back. A selection only changes the query, and is not elsewhere.
	let alive = true;
	$effect(() => () => {
		alive = false;
	});
	const where = () => window.location.pathname;

	/** The zoom a drill needs at least, and the zoom below which a flow canvas is left. */
	const DRILL_ZOOM = 2;
	const LEAVE_ZOOM = 0.5;

	const still = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
	const duration = still ? 0 : 350;

	// What Svelte Flow draws: the given nodes at their laid out positions.
	let drawn = $state.raw<N[]>([]);
	let drawnEdges = $state.raw<E[]>([]);
	let laidOut = $state(false);
	/** Whether the last fit has ended: the nodes stand where they will stay. */
	let settled = $state(false);
	let failure = $state<string>();
	let layoutRun = 0;
	let fittedKey: string | undefined;
	/** The zoom after the last fit: the thresholds are relative to it. */
	let fitted = 1;
	let leaving = false;

	$effect(() => {
		const given = nodes;
		const givenEdges = edges;
		const run = ++layoutRun;
		layouts.layout(given, givenEdges).then(
			(layout) => {
				if (run !== layoutRun) return;
				drawn = placed(given, layout);
				drawnEdges = routed(givenEdges, layout);
				laidOut = true;
				failure = undefined;
				const key = layoutKey(given, givenEdges);
				if (key !== fittedKey) {
					fittedKey = key;
					void fit();
				}
			},
			(error: unknown) => {
				if (run === layoutRun) failure = error instanceof Error ? error.message : String(error);
			}
		);
	});

	async function fit() {
		settled = false;
		// Wait for Svelte Flow to take the new nodes in.
		await Promise.resolve();
		await flow.fitView({ padding: '8%', duration, maxZoom: 1.4 });
		fitted = flow.getZoom();
		settled = true;
	}

	// When the area is resized on purpose (Trace mode's inspector opens or
	// closes, as `refit` says), the nodes are fitted again so that none is left
	// off screen. Nothing else refits: a dock toggled, or a window resized,
	// leaves the user's zoom and pan alone.
	let refitSeen = false;
	let lastRefit: unknown;
	$effect(() => {
		const value = refit;
		if (!refitSeen) {
			refitSeen = true;
			lastRefit = value;
			return;
		}
		if (value === lastRefit) return;
		lastRefit = value;
		// After the area took its new size.
		requestAnimationFrame(() =>
			requestAnimationFrame(() => {
				if (alive && laidOut && !leaving) void fit();
			})
		);
	});

	async function drill(id: string) {
		if (!ondrill || leaving) return;
		leaving = true;
		const start = where();
		await flow.fitView({ nodes: [{ id }], duration, maxZoom: 3, padding: '2%' });
		if (alive && where() === start) ondrill(id);
		else leaving = false;
	}

	/** The node under the pointer of an event, found where the pointer is now, not where it entered. */
	function nodeUnder(event: MouseEvent | TouchEvent): string | undefined {
		const point = 'clientX' in event ? event : event.touches[0];
		if (!point) return undefined;
		return nodeIdOf(document.elementFromPoint(point.clientX, point.clientY));
	}

	function moved(event: MouseEvent | TouchEvent | null, viewport: Viewport) {
		// Only what the user does drills; a fit does not.
		if (!event || leaving) return;
		const under = ondrill && viewport.zoom >= Math.max(DRILL_ZOOM, fitted * 1.8) ? nodeUnder(event) : undefined;
		if (under) {
			void drill(under);
		} else if (onleave && viewport.zoom <= Math.min(LEAVE_ZOOM, fitted * 0.55)) {
			leaving = true;
			onleave();
		}
	}

	function nodeIdOf(target: EventTarget | null): string | undefined {
		const element = target instanceof Element ? target.closest<HTMLElement>('.svelte-flow__node') : null;
		return element?.dataset.id;
	}

	// While a fit runs, the wheel is the canvas's own: a wheel would stop the
	// fit's animation where it is, and the canvas would settle with its nodes
	// off screen. The wheel that zoomed into a flow often goes on for a moment
	// after the flow's canvas opened (a trackpad's momentum), and it must not
	// spoil that canvas's first fit.
	function wheel(event: WheelEvent) {
		if (settled) return;
		event.preventDefault();
		event.stopPropagation();
	}

	function dblclick(event: MouseEvent) {
		const id = nodeIdOf(event.target);
		if (id) void drill(id);
	}

	// Svelte Flow selects a focused node with Enter or Space and lets it go with
	// Escape; the selection is the URL's, so it is taken from there.
	function keydown(event: KeyboardEvent) {
		const id = nodeIdOf(event.target);
		if (!id || (event.target as Element).closest('input, textarea, select, button')) return;
		if (event.key === 'Enter' || event.key === ' ') onselect(id);
		else if (event.key === 'Escape') onselect(undefined);
	}
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class="canvas" data-testid={testid} data-laid-out={laidOut ? '' : undefined} data-settled={settled ? '' : undefined} onwheelcapture={wheel} ondblclick={dblclick} onkeydown={keydown}>
	{#if failure}
		<p class="note" role="alert">The layout failed: {failure}</p>
	{/if}
	<SvelteFlow
		bind:nodes={drawn}
		bind:edges={drawnEdges}
		{nodeTypes}
		{edgeTypes}
		aria-label={label}
		minZoom={0.1}
		maxZoom={3}
		zoomOnDoubleClick={false}
		nodesDraggable={false}
		nodesConnectable={false}
		elementsSelectable={true}
		deleteKey={null}
		selectionKey={null}
		multiSelectionKey={null}
		defaultMarkerColor={null}
		proOptions={{ hideAttribution: false }}
		onnodeclick={({ node }) => onselect(node.id)}
		onpaneclick={() => onselect(undefined)}
		onmove={moved}
	>
		<Background gap={24} />
		<Controls showLock={false} />
	</SvelteFlow>
</div>

<style>
	.canvas {
		position: absolute;
		inset: 0;

		--xy-background-color: var(--bg);
		--xy-background-pattern-color: var(--line);
		--xy-edge-stroke: var(--line-strong);
		--xy-edge-stroke-selected: var(--ink);
		--xy-edge-stroke-width: 1.6;
		--xy-edge-label-background-color: var(--surface);
		--xy-edge-label-color: var(--ink);
		--xy-controls-button-background-color: var(--surface);
		--xy-controls-button-background-color-hover: var(--raised);
		--xy-controls-button-color: var(--ink);
		--xy-controls-button-color-hover: var(--ink);
		--xy-controls-button-border-color: var(--line);
		--xy-attribution-background-color: transparent;
	}

	.canvas :global(.svelte-flow) {
		background: var(--bg);
	}

	.canvas :global(.svelte-flow__attribution a) {
		color: var(--ink-2);
	}

	.canvas :global(.svelte-flow__controls) {
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
		overflow: hidden;
	}

	.canvas :global(.svelte-flow__controls-button svg) {
		fill: currentColor;
	}

	/* A node is focused as a whole: the ring of the console, around its own card. */
	.canvas :global(.svelte-flow__node:focus-visible) {
		outline: 2px solid var(--focus);
		outline-offset: 3px;
		border-radius: var(--radius);
	}

	/* Edges take the routes of the layout; the handles only anchor them. */
	.canvas :global(.svelte-flow__handle) {
		width: 1px;
		height: 1px;
		min-width: 0;
		min-height: 0;
		border: 0;
		opacity: 0;
	}

	.note {
		position: absolute;
		top: 12px;
		left: 12px;
		z-index: 5;
		padding: 6px 10px;
		background: var(--bad-wash);
		border: 1px solid var(--bad);
		border-radius: var(--radius-s);
	}
</style>
