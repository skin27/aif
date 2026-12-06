<script lang="ts">
	import type { EdgeTypes, NodeTypes } from '@xyflow/svelte';
	import { flowCanvas } from '#lib/design/graph.ts';
	import { getDesign } from '#lib/stores/context.ts';
	import Canvas from './Canvas.svelte';
	import CanvasState from './CanvasState.svelte';
	import StepEdgeView from './StepEdgeView.svelte';
	import StepNodeView from './StepNodeView.svelte';

	// The flow canvas: the steps of one flow as nodes, their links as edges.
	interface Props {
		flow: string;
	}

	let { flow }: Props = $props();

	const design = getDesign();

	const nodeTypes: NodeTypes = { step: StepNodeView };
	const edgeTypes: EdgeTypes = { steplink: StepEdgeView };

	const node = $derived(design.flow(flow));
	const canvas = $derived.by(() => {
		if (!node) return undefined;
		return flowCanvas({
			flow: node,
			diagnostics: design.content.diagnostics,
			changes: design.content.changes,
			selected: design.view.step
		});
	});
</script>

{#if canvas}
	<Canvas
		nodes={canvas.nodes}
		edges={canvas.edges}
		{nodeTypes}
		{edgeTypes}
		label="Steps of the flow {flow}"
		testid="flow-canvas"
		onselect={(id) => design.select(id)}
		onleave={() => design.openIntegration()}
	/>
{:else if design.content.graph}
	<div class="gone" role="status">
		<p>The revision shown has no flow “{flow}”.</p>
		<p><a class="btn" href={design.href({ flow: undefined, step: undefined, select: undefined })}>Show the integration</a></p>
	</div>
{:else}
	<CanvasState />
{/if}

<style>
	.gone {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 10px;
		padding-top: 14vh;
		color: var(--ink-2);
	}
</style>
