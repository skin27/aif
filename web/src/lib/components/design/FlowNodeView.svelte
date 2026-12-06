<script lang="ts">
	import { Handle, Position, type NodeProps } from '@xyflow/svelte';
	import type { FlowCanvasNode } from '#lib/design/graph.ts';
	import { formatCount, formatExact } from '#lib/format.ts';
	import LitMark from '../trace/LitMark.svelte';
	import ChangeMark from './ChangeMark.svelte';
	import DiagnosticBadge from './DiagnosticBadge.svelte';

	// A flow on the integration canvas: its name and id, entry or not, its
	// steps, its live counts and its diagnostics. Everything is text.
	let { data, selected }: NodeProps<FlowCanvasNode> = $props();

	const flow = $derived(data.flow);
	const steps = $derived(flow.steps.length);
</script>

<Handle type="target" position={Position.Left} isConnectable={false} />
<div
	class="node"
	class:selected
	data-testid="flow-node"
	data-id={flow.id}
	data-change={data.change}
	data-lit={data.lit?.outcome}
	data-off-path={data.tracing && !data.lit ? '' : undefined}
>
	<div class="head">
		<div class="names">
			<p class="name" title={flow.name ?? flow.id}>{flow.name ?? flow.id}</p>
			<p class="id" title={flow.id}>{flow.id}</p>
		</div>
		<div class="marks">
			{#if data.change}<ChangeMark change={data.change} />{/if}
			<DiagnosticBadge count={data.diagnostics} />
		</div>
	</div>
	<p class="facts">
		{#if flow.entry}
			<span class="entry" data-testid="entry-mark" title="Takes messages from outside the integration">
				<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
					<path d="M1.5 8h8m-3-3 3 3-3 3M11 2.5h3v11h-3" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" />
				</svg>
				entry
			</span>
		{/if}
		<span data-testid="step-count">{steps} {steps === 1 ? 'step' : 'steps'}</span>
	</p>
	<dl class="counts" data-testid="flow-counts">
		<div title={data.counters ? formatExact(data.counters.processed) : undefined}>
			<dt>Processed</dt>
			<dd data-count="processed">{data.counters ? formatCount(data.counters.processed) : '–'}</dd>
		</div>
		<div title={data.counters ? formatExact(data.counters.failed) : undefined}>
			<dt>Failed</dt>
			<dd data-count="failed">{data.counters ? formatCount(data.counters.failed) : '–'}</dd>
		</div>
		<div>
			<dt>In flight</dt>
			<dd data-count="inFlight">{data.counters ? formatCount(data.counters.inFlight) : '–'}</dd>
		</div>
	</dl>
	<LitMark lit={data.lit} tracing={data.tracing === true} />
</div>
<Handle type="source" position={Position.Right} isConnectable={false} />

<style>
	.node {
		display: flex;
		flex-direction: column;
		gap: 6px;
		box-sizing: border-box;
		width: 100%;
		height: 100%;
		padding: 9px 11px;
		color: var(--ink);
		background: var(--surface);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius);
		cursor: pointer;
	}

	.node.selected {
		border-color: var(--ink);
		box-shadow: 0 0 0 1px var(--ink);
	}

	.node[data-change] {
		border-left: 4px solid var(--series);
	}

	/* On the path of the execution: a heavier frame; failed, heavier still. Off it: dashed and faint. */
	.node[data-lit] {
		border-width: 2px;
		border-color: var(--ink-2);
	}

	.node[data-lit='failed'] {
		border-color: var(--bad);
		box-shadow: inset 4px 0 0 var(--bad);
	}

	.node[data-off-path] {
		border-style: dashed;
		opacity: 0.6;
	}

	.head {
		display: flex;
		justify-content: space-between;
		gap: 6px;
		min-width: 0;
	}

	.names {
		min-width: 0;
	}

	.name {
		overflow: hidden;
		font-weight: 650;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.id {
		overflow: hidden;
		font-family: var(--mono);
		font-size: 0.75rem;
		color: var(--ink-2);
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.marks {
		display: flex;
		flex: none;
		flex-direction: column;
		align-items: flex-end;
		gap: 3px;
	}

	.facts {
		display: flex;
		gap: 10px;
		font-size: 0.78rem;
		color: var(--ink-2);
	}

	.entry {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		font-weight: 600;
		color: var(--ink);
	}

	.counts {
		display: grid;
		grid-template-columns: repeat(3, 1fr);
		gap: 6px;
		margin: 0;
	}

	dt {
		font-size: 0.66rem;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	dd {
		margin: 0;
		font-size: 0.85rem;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}
</style>
