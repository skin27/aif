<script lang="ts">
	import { describeDiagnostics, type DiagnosticCount } from '#lib/design/graph.ts';

	// How many diagnostics a node has: a shape and a number, never colour alone.
	interface Props {
		count: DiagnosticCount;
	}

	let { count }: Props = $props();

	const total = $derived(count.errors + count.warnings);
	const words = $derived(describeDiagnostics(count));
</script>

{#if total > 0}
	<span
		class="badge"
		class:error={count.errors > 0}
		title={words}
		data-testid="diagnostics-badge"
		data-errors={count.errors}
		data-warnings={count.warnings}
	>
		<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true">
			{#if count.errors > 0}
				<path d="M5.1 1h5.8L15 5.1v5.8L10.9 15H5.1L1 10.9V5.1z" fill="currentColor" />
				<path d="M8 4.5v4.2M8 11v.5" stroke="var(--surface)" stroke-width="1.8" stroke-linecap="round" />
			{:else}
				<path d="M8 1.8 15 14H1z" fill="currentColor" />
				<path d="M8 6.2v3.6M8 11.6v.4" stroke="var(--surface)" stroke-width="1.7" stroke-linecap="round" />
			{/if}
		</svg>
		<span aria-hidden="true">{total}</span>
		<span class="sr-only">{words}</span>
	</span>
{/if}

<style>
	.badge {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		padding: 0 5px;
		font-size: 0.75rem;
		font-weight: 700;
		color: var(--ink);
		background: var(--warn-wash);
		border: 1px solid var(--warn);
		border-radius: 999px;
		font-variant-numeric: tabular-nums;
	}

	.badge svg {
		color: var(--warn);
	}

	.badge.error {
		background: var(--bad-wash);
		border-color: var(--bad);
	}

	.badge.error svg {
		color: var(--bad);
	}
</style>
