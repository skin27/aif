<script lang="ts">
	import type { IntegrationState } from '#lib/api/types.ts';
	import { STATE_LABEL } from '#lib/states.ts';

	interface Props {
		state: IntegrationState;
		/**
		 * Never moves: for a badge that names a state rather than shows one,
		 * such as a filter chip. Only a tile that is starting may spin.
		 */
		still?: boolean;
	}

	// Not named `state` here: that would shadow the rune.
	let { state: current, still = false }: Props = $props();
</script>

<!-- A word and a shape; each state has its own shape, so colour is never the only cue. -->
<span class="badge" data-state={current}>
	<svg class="shape" viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
		{#if current === 'running'}
			<circle cx="8" cy="8" r="5.5" fill="currentColor" />
		{:else if current === 'stopped'}
			<rect x="3.5" y="3.5" width="9" height="9" rx="1.5" fill="none" stroke="currentColor" stroke-width="2" />
		{:else if current === 'starting'}
			<g class:turn={!still}>
				<circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="2" opacity="0.3" />
				<path d="M8 2.5a5.5 5.5 0 0 1 5.5 5.5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
			</g>
		{:else if current === 'stopping'}
			<rect x="3.5" y="3.5" width="9" height="9" rx="1.5" fill="none" stroke="currentColor" stroke-width="2" stroke-dasharray="2.5 2" />
		{:else if current === 'degraded'}
			<path d="M8 1.8 15 14H1z" fill="currentColor" />
			<path d="M8 6.2v3.6M8 11.6v.4" stroke="var(--surface)" stroke-width="1.7" stroke-linecap="round" />
		{:else}
			<path d="M5.1 1h5.8L15 5.1v5.8L10.9 15H5.1L1 10.9V5.1z" fill="currentColor" />
			<path d="m5.6 5.6 4.8 4.8m0-4.8-4.8 4.8" stroke="var(--surface)" stroke-width="1.7" stroke-linecap="round" />
		{/if}
	</svg>
	<span class="word">{STATE_LABEL[current]}</span>
</span>

<style>
	.badge {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		font-size: 0.8rem;
		font-weight: 600;
		letter-spacing: 0.01em;
		white-space: nowrap;
		color: var(--ink);
	}

	.shape {
		flex: none;
		color: var(--idle);
	}

	[data-state='running'] .shape {
		color: var(--ok);
	}

	[data-state='degraded'] .shape {
		color: var(--warn);
	}

	[data-state='failed'] .shape {
		color: var(--bad);
	}

	.turn {
		transform-origin: 8px 8px;
		animation: turn 1.4s linear infinite;
	}

	@keyframes turn {
		to {
			transform: rotate(360deg);
		}
	}
</style>
