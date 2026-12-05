<script lang="ts">
	import type { ChangeMark } from '#lib/design/graph.ts';

	// Added or changed against the base version of the draft: a word and a shape.
	interface Props {
		change: ChangeMark;
		/** What changed, for the hover. */
		detail?: string;
	}

	let { change, detail }: Props = $props();
</script>

<span class="mark" data-change={change} data-testid="change-mark" title={detail}>
	<svg viewBox="0 0 16 16" width="11" height="11" aria-hidden="true">
		{#if change === 'added'}
			<path d="M8 3v10M3 8h10" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" />
		{:else}
			<circle cx="8" cy="8" r="4" fill="currentColor" />
		{/if}
	</svg>
	{change}
</span>

<style>
	.mark {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		padding: 0 5px;
		font-size: 0.68rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink);
		border: 1px solid var(--series);
		border-radius: 4px;
	}

	.mark svg {
		color: var(--series);
	}
</style>
