<script lang="ts">
	import { BaseEdge, EdgeLabel, getBezierPath, type EdgeProps } from '@xyflow/svelte';
	import { stepEdgeWords, type StepCanvasEdge } from '#lib/design/graph.ts';
	import { routePath } from '#lib/design/layout.ts';

	// A link between steps. `next` is a plain line; a branch carries its rule
	// and a short form of its condition (the whole of it on hover); `error`
	// and `compensate` are dashed and say so in a word. It follows the route
	// of the layout when there is one.
	let { id, sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition, markerEnd, data }: EdgeProps<StepCanvasEdge> =
		$props();

	const geometry = $derived.by(() => {
		if (data?.route && data.route.points.length >= 2) {
			const { path, middle } = routePath(data.route.points);
			return { path, label: data.route.label ?? middle };
		}
		const [path, x, y] = getBezierPath({ sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition });
		return { path, label: { x, y } };
	});
	const kind = $derived(data?.kind ?? 'next');
	const dashed = $derived(kind === 'error' || kind === 'compensate');
	const words = $derived(data ? stepEdgeWords(data) : '');
</script>

<!-- Along the path of the execution shown: a heavier line. -->
<BaseEdge
	{id}
	path={geometry.path}
	{markerEnd}
	class={data?.lit ? 'lit' : undefined}
	style={[dashed ? 'stroke-dasharray: 6 4' : '', data?.lit ? 'stroke-width: 3.2; stroke: var(--ink)' : ''].filter(Boolean).join('; ') || undefined}
/>
{#if words}
	<EdgeLabel x={geometry.label.x} y={geometry.label.y}>
		<span class="label" data-kind={kind} data-testid="edge-label" title={data?.condition ?? words}>{words}</span>
	</EdgeLabel>
{/if}

<style>
	.label {
		display: inline-block;
		max-width: 18rem;
		padding: 1px 6px;
		overflow: hidden;
		font-family: var(--mono);
		font-size: 0.72rem;
		text-overflow: ellipsis;
		white-space: nowrap;
		color: var(--ink);
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: 4px;
	}

	.label[data-kind='error'],
	.label[data-kind='compensate'] {
		border-style: dashed;
	}
</style>
