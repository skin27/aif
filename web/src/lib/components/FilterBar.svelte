<script lang="ts">
	import type { IntegrationState } from '#lib/api/types.ts';
	import { STATES, type UiStore } from '#lib/stores/ui.svelte.ts';
	import StateBadge from './StateBadge.svelte';

	interface Props {
		ui: UiStore;
		/** How many integrations are in each state, before filtering. */
		counts: Record<IntegrationState, number>;
		total: number;
		shown: number;
	}

	let { ui, counts, total, shown }: Props = $props();
</script>

<div class="filter" role="search" aria-label="Filter integrations">
	<label class="sr-only" for="tile-filter">Filter by name or id</label>
	<div class="field">
		<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
			<circle cx="7" cy="7" r="4.5" fill="none" stroke="currentColor" stroke-width="1.7" />
			<path d="m10.5 10.5 3.5 3.5" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" />
		</svg>
		<input
			id="tile-filter"
			type="search"
			placeholder="Filter by name or id"
			autocomplete="off"
			spellcheck="false"
			bind:value={ui.query}
		/>
	</div>

	<div class="chips" role="group" aria-label="Filter by state">
		{#each STATES as option (option)}
			<button
				type="button"
				class="chip"
				aria-pressed={ui.hasState(option)}
				data-state-filter={option}
				data-empty={counts[option] === 0 ? '' : undefined}
				onclick={() => ui.toggleState(option)}
			>
				<StateBadge state={option} still />
				<span class="n">{counts[option]}</span>
			</button>
		{/each}
	</div>

	{#if ui.active}
		<button type="button" class="clear" onclick={() => ui.clear()}>Clear filter</button>
	{/if}

	<p class="shown" aria-live="polite" data-testid="shown">
		{#if ui.active}
			{shown} of {total}
		{:else}
			{total} {total === 1 ? 'integration' : 'integrations'}
		{/if}
	</p>
</div>

<style>
	.filter {
		display: flex;
		flex: 1;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px 10px;
		min-width: 0;
	}

	.field {
		position: relative;
		flex: 0 1 15rem;
		min-width: 10rem;
	}

	.field svg {
		position: absolute;
		top: 50%;
		left: 9px;
		color: var(--ink-2);
		transform: translateY(-50%);
		pointer-events: none;
	}

	input {
		width: 100%;
		height: 2rem;
		padding: 0 8px 0 29px;
		font-size: 0.88rem;
		background: var(--well);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius-s);
	}

	input::placeholder {
		color: var(--ink-2);
		opacity: 1;
	}

	.chips {
		display: flex;
		flex-wrap: wrap;
		gap: 4px;
	}

	.chip {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		height: 2rem;
		padding: 0 8px;
		background: transparent;
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
		cursor: pointer;
	}

	.chip:hover {
		border-color: var(--line-strong);
	}

	/* Pressed is a filled chip with a heavier frame, not a colour. */
	.chip[aria-pressed='true'] {
		background: var(--raised);
		border-color: var(--ink);
		box-shadow: inset 0 0 0 1px var(--ink);
	}

	/* An empty state fades its shape; its words keep their contrast. */
	.chip[data-empty] :global(.shape) {
		opacity: 0.45;
	}

	.n {
		font-size: 0.8rem;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
		color: var(--ink-2);
	}

	.clear {
		height: 2rem;
		padding: 0 10px;
		font-size: 0.85rem;
		background: transparent;
		border: 1px solid var(--line-strong);
		border-radius: var(--radius-s);
		cursor: pointer;
	}

	.clear:hover {
		background: var(--raised);
	}

	.shown {
		margin-left: auto;
		font-size: 0.85rem;
		font-variant-numeric: tabular-nums;
		color: var(--ink-2);
		white-space: nowrap;
	}
</style>
