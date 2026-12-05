<script lang="ts">
	import { untrack } from 'svelte';
	import { marks, type Emphasis } from '#lib/emphasis.ts';
	import { formatCount, formatExact, isCompact } from '#lib/format.ts';

	interface Props {
		label: string;
		value: number;
		/** Names the count for tests: `data-count`. */
		name: string;
		/** Which changes are marked; see `marks`. */
		emphasis: Emphasis;
	}

	let { label, value, name, emphasis }: Props = $props();

	// A change is marked by a brief emphasis. Two identical animations take
	// turns, so that a change during the emphasis starts it again. The first
	// value a tile is given is not a change.
	let turn = $state(0);
	let seen: number | undefined;
	let lastMarkedAt: number | undefined;

	$effect(() => {
		const next = value;
		const now = performance.now();
		if (seen !== undefined && marks(emphasis, { previous: seen, next, now, lastMarkedAt })) {
			turn = untrack(() => turn) === 1 ? 2 : 1;
			lastMarkedAt = now;
		}
		seen = next;
	});
</script>

<div class="count">
	<dt>{label}</dt>
	<dd
		class:mark-a={turn === 1}
		class:mark-b={turn === 2}
		data-count={name}
		data-value={value}
		title={isCompact(value) ? formatExact(value) : undefined}
	>
		{#if isCompact(value)}
			<span aria-hidden="true">{formatCount(value)}</span>
			<span class="sr-only">{formatExact(value)}</span>
		{:else}
			{formatExact(value)}
		{/if}
	</dd>
</div>

<style>
	.count {
		display: flex;
		flex-direction: column;
		gap: 1px;
		min-width: 0;
	}

	dt {
		font-size: 0.68rem;
		font-weight: 600;
		letter-spacing: 0.07em;
		text-transform: uppercase;
		color: var(--ink-2);
		white-space: nowrap;
	}

	dd {
		font-size: 1.45rem;
		font-weight: 650;
		line-height: 1.15;
		font-variant-numeric: tabular-nums;
		letter-spacing: -0.01em;
		color: var(--ink);
		white-space: nowrap;
	}

	.mark-a {
		animation: mark-a 900ms ease-out;
	}

	.mark-b {
		animation: mark-b 900ms ease-out;
	}

	@keyframes mark-a {
		from {
			color: var(--flash);
			text-shadow: 0 0 10px var(--series);
		}
	}

	@keyframes mark-b {
		from {
			color: var(--flash);
			text-shadow: 0 0 10px var(--series);
		}
	}

	@media (prefers-reduced-motion: reduce) {
		.mark-a,
		.mark-b {
			animation: none;
		}
	}
</style>
