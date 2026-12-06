<script module lang="ts">
	import type { ToolTier } from '#lib/api/types.ts';

	/** The tier of a tool in a word: what it may touch. */
	export const TIER_LABEL: Record<ToolTier, string> = {
		read: 'Read',
		ui: 'View',
		draft: 'Draft',
		mutate: 'Change'
	};
</script>

<script lang="ts">
	import type { ToolCall } from '#lib/api/types.ts';

	// One tool call of the assistant: its tier (a shape and a word), what it
	// did in one line, and whether it runs, is done or failed.
	interface Props {
		call: ToolCall;
		/** The turn of the message has ended: a call without `ok` will not finish. */
		ended?: boolean;
	}

	let { call, ended = false }: Props = $props();

	// `tool.start` carries no `ok`: the call runs until `tool.end` says how it
	// went, or did not finish when its turn ended without saying.
	const status = $derived(call.ok === undefined ? (ended ? 'not finished' : 'running') : call.ok ? 'done' : 'failed');
	const title = $derived(
		`${call.name}${call.durationMs !== undefined ? `, ${Math.round(call.durationMs)} ms` : ''}`
	);
</script>

<li class="chip" data-testid="tool-chip" data-tier={call.tier} data-status={status} data-name={call.name} {title}>
	<span class="tier">
		<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
			{#if call.tier === 'read'}
				<circle cx="7" cy="7" r="4" fill="none" stroke="currentColor" stroke-width="1.8" /><path d="m10 10 4 4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
			{:else if call.tier === 'ui'}
				<rect x="1.5" y="3" width="13" height="10" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.6" /><path d="M1.5 6h13" stroke="currentColor" stroke-width="1.6" />
			{:else if call.tier === 'draft'}
				<path d="m3 13 1-3.5L11 2.5 13.5 5 6.5 12z" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" />
			{:else}
				<path d="M8 1.5 14.5 8 8 14.5 1.5 8z" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round" /><path d="M8 5v3.5M8 10.6v.4" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" />
			{/if}
		</svg>
		{TIER_LABEL[call.tier] ?? call.tier}
	</span>
	<span class="summary">{call.summary || call.name}</span>
	<span class="status">
		<svg viewBox="0 0 16 16" width="11" height="11" aria-hidden="true">
			{#if status === 'running'}
				<g class="turn"><circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="2" opacity="0.3" /><path d="M8 2.5a5.5 5.5 0 0 1 5.5 5.5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" /></g>
			{:else if status === 'not finished'}
				<circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="2" stroke-dasharray="2.5 2" />
			{:else if status === 'done'}
				<path d="m3 8.5 3.2 3L13 4.5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" />
			{:else}
				<path d="m4 4 8 8m0-8-8 8" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
			{/if}
		</svg>
		{status}
	</span>
	{#if status === 'failed' && call.error}
		<span class="error">{call.error}</span>
	{/if}
</li>

<style>
	.chip {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 2px 8px;
		padding: 3px 7px;
		font-size: 0.78rem;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.chip[data-tier='mutate'] {
		border-color: var(--line-strong);
	}

	.tier {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		font-size: 0.68rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.tier svg {
		align-self: center;
	}

	.summary {
		flex: 1;
		min-width: 8rem;
		overflow-wrap: anywhere;
	}

	.status {
		display: inline-flex;
		align-items: center;
		gap: 3px;
		font-size: 0.72rem;
		color: var(--ink-2);
	}

	.status svg {
		align-self: center;
	}

	[data-status='done'] .status svg {
		color: var(--ok);
	}

	[data-status='failed'] .status svg {
		color: var(--bad);
	}

	.error {
		flex-basis: 100%;
		color: var(--ink);
		overflow-wrap: anywhere;
	}

	.turn {
		transform-origin: 8px 8px;
		animation: turn 1s linear infinite;
	}

	@keyframes turn {
		to {
			transform: rotate(360deg);
		}
	}
</style>
