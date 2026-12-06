<script lang="ts">
	import { formatClock } from '#lib/format.ts';
	import { formatDuration } from '#lib/trace/list.ts';
	import { OUTCOME_LABEL, type LitNode } from '#lib/trace/path.ts';

	// How an execution went through a node of the canvas: a shape and a word
	// for how it ended, how long it took, when, and for a failed one its
	// error, as plain text (the runtime's words, never markup).
	interface Props {
		lit: LitNode | undefined;
		/** Whether the path of an execution is shown at all: a node off it says so. */
		tracing: boolean;
	}

	let { lit, tracing }: Props = $props();
</script>

{#if lit}
	<div class="trace" data-testid="node-trace" data-outcome={lit.outcome}>
		<span class="outcome">
			<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
				{#if lit.outcome === 'failed'}
					<path d="M5.1 1h5.8L15 5.1v5.8L10.9 15H5.1L1 10.9V5.1z" fill="currentColor" />
				{:else if lit.outcome === 'caught'}
					<path d="M8 1.8 15 14H1z" fill="currentColor" />
				{:else if lit.outcome === 'ok'}
					<circle cx="8" cy="8" r="6" fill="currentColor" />
				{:else}
					<circle cx="8" cy="8" r="5" fill="none" stroke="currentColor" stroke-width="2" />
				{/if}
			</svg>
			<span data-testid="node-outcome">{OUTCOME_LABEL[lit.outcome]}</span>
		</span>
		<span class="took" data-testid="node-duration">{formatDuration(lit.durationMs)}</span>
		<time class="when" datetime={lit.time} data-testid="node-time">{formatClock(new Date(lit.time))}</time>
		{#if lit.transitions > 1}<span class="times" title="It passed here {lit.transitions} times">×{lit.transitions}</span>{/if}
	</div>
	{#if lit.error}
		<!-- The runtime's words: text, never markup. -->
		<p class="error" data-testid="node-error" title={lit.error}>{lit.error}</p>
	{/if}
{:else if tracing}
	<p class="off" data-testid="node-off-path">Not on this path</p>
{/if}

<style>
	.trace {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 2px 8px;
		padding-top: 4px;
		font-size: 0.74rem;
		border-top: 1px solid var(--line);
	}

	.outcome {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		font-weight: 700;
	}

	.outcome svg {
		color: var(--idle);
	}

	[data-outcome='ok'] .outcome svg {
		color: var(--ok);
	}

	[data-outcome='failed'] .outcome svg {
		color: var(--bad);
	}

	[data-outcome='caught'] .outcome svg {
		color: var(--warn);
	}

	.took,
	.when,
	.times {
		font-variant-numeric: tabular-nums;
		color: var(--ink-2);
	}

	.error {
		display: -webkit-box;
		overflow: hidden;
		font-family: var(--mono);
		font-size: 0.7rem;
		line-height: 1.3;
		overflow-wrap: anywhere;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
		padding: 1px 4px;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.off {
		padding-top: 4px;
		font-size: 0.72rem;
		font-style: italic;
		color: var(--ink-2);
		border-top: 1px dashed var(--line);
	}
</style>
