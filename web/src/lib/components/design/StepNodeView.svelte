<script lang="ts">
	import { Handle, Position, type NodeProps } from '@xyflow/svelte';
	import { STEP_KIND_LABEL, type StepCanvasNode } from '#lib/design/graph.ts';
	import LitMark from '../trace/LitMark.svelte';
	import ChangeMark from './ChangeMark.svelte';
	import DiagnosticBadge from './DiagnosticBadge.svelte';
	import StepKindIcon from './StepKindIcon.svelte';

	// A step on the flow canvas: its id, its kind (a shape and a word), its
	// function as a chip, and its diagnostics.
	let { data, selected }: NodeProps<StepCanvasNode> = $props();

	const step = $derived(data.step);
	const changed = $derived(data.changedOptions?.length ? `Changed: ${data.changedOptions.join(', ')}` : undefined);
</script>

<Handle type="target" position={Position.Left} isConnectable={false} />
<div
	class="node"
	class:selected
	data-testid="step-node"
	data-id={step.id}
	data-kind={step.kind}
	data-change={data.change}
	data-lit={data.lit?.outcome}
	data-off-path={data.tracing && !data.lit ? '' : undefined}
>
	<div class="head">
		<span class="kind" title={STEP_KIND_LABEL[step.kind]}>
			<StepKindIcon kind={step.kind} />
			<span class="word">{STEP_KIND_LABEL[step.kind]}</span>
		</span>
		<span class="marks">
			{#if data.change}<ChangeMark change={data.change} detail={changed} />{/if}
			<DiagnosticBadge count={data.diagnostics} />
		</span>
	</div>
	<p class="id" title={step.id}>{step.id}</p>
	<p class="chips">
		<code class="chip" title={step.uri} data-testid="function-chip">{step.function}</code>
		{#if step.errorStep}<span class="catches" title="Catches the failures of step {step.errorStep}">catches {step.errorStep}</span>{/if}
	</p>
	<LitMark lit={data.lit} tracing={data.tracing === true} />
</div>
<Handle type="source" position={Position.Right} isConnectable={false} />

<style>
	.node {
		display: flex;
		flex-direction: column;
		gap: 4px;
		box-sizing: border-box;
		width: 100%;
		height: 100%;
		padding: 7px 10px;
		color: var(--ink);
		background: var(--surface);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius);
		cursor: pointer;
	}

	.node[data-kind='router'] {
		border-radius: 3px;
	}

	.node[data-kind='error'] {
		border-style: dashed;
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
		align-items: center;
		justify-content: space-between;
		gap: 6px;
	}

	.kind {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		font-size: 0.7rem;
		font-weight: 600;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.kind :global(svg) {
		color: var(--ink);
	}

	.marks {
		display: inline-flex;
		gap: 4px;
	}

	.id {
		overflow: hidden;
		font-weight: 650;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.chips {
		display: flex;
		gap: 6px;
		min-width: 0;
		font-size: 0.75rem;
	}

	.chip {
		padding: 0 6px;
		background: var(--raised);
		border: 1px solid var(--line);
		border-radius: 999px;
	}

	.catches {
		overflow: hidden;
		color: var(--ink-2);
		text-overflow: ellipsis;
		white-space: nowrap;
	}
</style>
