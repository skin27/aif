<script lang="ts">
	import type { StepKind } from '#lib/api/types.ts';

	// Each kind of step has a shape of its own; the word goes beside it.
	interface Props {
		kind: StepKind;
		size?: number;
	}

	let { kind, size = 16 }: Props = $props();
</script>

<svg class="kind" viewBox="0 0 16 16" width={size} height={size} aria-hidden="true" data-kind={kind}>
	{#if kind === 'source'}
		<!-- a circle that sends: where messages come from -->
		<circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-width="1.6" />
		<path d="M6.5 5.2 10.8 8l-4.3 2.8z" fill="currentColor" />
	{:else if kind === 'router'}
		<!-- a diamond: a decision -->
		<path d="M8 1.5 14.5 8 8 14.5 1.5 8z" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" />
		<path d="M5.5 8h5" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
	{:else if kind === 'sink'}
		<!-- a box with a wall: where messages end -->
		<rect x="2" y="3" width="10" height="10" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.6" />
		<path d="M14 2.5v11" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
	{:else if kind === 'error'}
		<!-- a bolt: what runs on a failure -->
		<path d="M9.5 1.5 3.5 9h4l-1 5.5 6-7.5h-4z" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linejoin="round" />
	{:else}
		<!-- a plain rounded square: something done to the message -->
		<rect x="2" y="2" width="12" height="12" rx="3" fill="none" stroke="currentColor" stroke-width="1.6" />
		<circle cx="8" cy="8" r="1.8" fill="currentColor" />
	{/if}
</svg>
