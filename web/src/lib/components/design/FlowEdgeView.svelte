<script lang="ts">
	import { BaseEdge, EdgeLabel, getBezierPath, type EdgeProps } from '@xyflow/svelte';
	import type { FlowCanvasEdge } from '#lib/design/graph.ts';
	import { routePath } from '#lib/design/layout.ts';

	// A message path between flows: its kind (queue, flowlink, ...) and the
	// URI of the step that sends, such as `queue:review`. It follows the
	// route of the layout when there is one.
	let { id, sourceX, sourceY, targetX, targetY, sourcePosition, targetPosition, markerEnd, data }: EdgeProps<FlowCanvasEdge> =
		$props();

	const geometry = $derived.by(() => {
		if (data?.route && data.route.points.length >= 2) {
			const { path, middle } = routePath(data.route.points);
			return { path, label: data.route.label ?? middle };
		}
		const [path, x, y] = getBezierPath({ sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition });
		return { path, label: { x, y } };
	});
</script>

<!-- Along the path of the execution shown: a heavier line. -->
<BaseEdge {id} path={geometry.path} {markerEnd} class={data?.lit ? 'lit' : undefined} style={data?.lit ? 'stroke-width: 3.2; stroke: var(--ink)' : undefined} />
{#if data}
	<EdgeLabel x={geometry.label.x} y={geometry.label.y}>
		<span class="label" data-testid="flow-edge-label" title="{data.kind} from step {data.step}: {data.uri}">
			<span class="kind">{data.kind}</span>
			<code>{data.uri}</code>
		</span>
	</EdgeLabel>
{/if}

<style>
	.label {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		padding: 1px 6px;
		font-size: 0.72rem;
		white-space: nowrap;
		color: var(--ink);
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: 4px;
	}

	.kind {
		font-size: 0.66rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}
</style>
