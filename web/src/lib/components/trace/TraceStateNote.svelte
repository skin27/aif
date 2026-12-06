<script lang="ts">
	import type { TraceProblemState } from '#lib/trace/list.ts';

	// What cannot be had, shown as a state and not as an error: expired, the
	// instance gone or unavailable, a search still running (with a retry),
	// no access to payloads. The words say what it means and what can be done.
	interface Props {
		state: TraceProblemState;
		onretry?: () => void;
		busy?: boolean;
		testid?: string;
	}

	let { state: shown, onretry, busy = false, testid = 'trace-state' }: Props = $props();
</script>

<div class="state" role="status" data-testid={testid} data-kind={shown.kind}>
	<p class="title">
		<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true">
			{#if shown.kind === 'searching'}
				<circle cx="7" cy="7" r="4.5" fill="none" stroke="currentColor" stroke-width="1.8" /><path d="m10.4 10.4 3.6 3.6" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
			{:else if shown.kind === 'expired'}
				<circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-width="1.6" /><path d="M8 4.5V8l2.5 1.6" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
			{:else if shown.kind === 'instance-gone' || shown.kind === 'instance-unavailable'}
				<rect x="2" y="3" width="12" height="10" rx="1.5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-dasharray={shown.kind === 'instance-gone' ? '2.5 2' : undefined} />
			{:else}
				<path d="M8 1.8 15 14H1z" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" />
			{/if}
		</svg>
		<strong data-testid="{testid}-title">{shown.title}</strong>
	</p>
	<p class="detail">{shown.detail}</p>
	{#if shown.retry && onretry}
		<p>
			<button type="button" class="btn small" onclick={onretry} disabled={busy} aria-busy={busy} data-testid="{testid}-retry">
				{busy ? 'Asking…' : shown.kind === 'searching' ? 'Search again' : 'Try again'}
			</button>
		</p>
	{/if}
</div>

<style>
	.state {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 8px 10px;
		font-size: 0.85rem;
		background: var(--well);
		border: 1px dashed var(--line-strong);
		border-radius: var(--radius-s);
	}

	.title {
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.title svg {
		color: var(--ink-2);
	}

	.detail {
		color: var(--ink-2);
		overflow-wrap: anywhere;
	}
</style>
