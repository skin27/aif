<script lang="ts">
	import type { EdgeTypes, NodeTypes } from '@xyflow/svelte';
	import { integrationCanvas } from '#lib/design/graph.ts';
	import { getDesign } from '#lib/stores/context.ts';
	import Canvas from './Canvas.svelte';
	import CanvasState from './CanvasState.svelte';
	import FlowEdgeView from './FlowEdgeView.svelte';
	import FlowNodeView from './FlowNodeView.svelte';

	// The integration canvas: its flows as nodes, the message paths between them as edges.
	const design = getDesign();

	const nodeTypes: NodeTypes = { flow: FlowNodeView };
	const edgeTypes: EdgeTypes = { flowlink: FlowEdgeView };

	const canvas = $derived.by(() => {
		const graph = design.content.graph;
		if (!graph) return undefined;
		return integrationCanvas({
			graph,
			flows: design.integration.detail?.flows,
			diagnostics: design.content.diagnostics,
			changes: design.content.changes,
			selected: design.view.select
		});
	});
</script>

{#if canvas}
	<Canvas
		nodes={canvas.nodes}
		edges={canvas.edges}
		{nodeTypes}
		{edgeTypes}
		label="Flows of the integration"
		testid="integration-canvas"
		onselect={(id) => design.select(id)}
		ondrill={(id) => design.openFlow(id)}
	/>
{:else}
	<CanvasState />
{/if}
