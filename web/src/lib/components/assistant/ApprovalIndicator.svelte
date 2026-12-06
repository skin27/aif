<script lang="ts">
	import { describeProblem } from '#lib/problem.ts';
	import { getChanges } from '#lib/stores/context.ts';
	import ApprovalCard from './ApprovalCard.svelte';

	// In the header of every view: how many change requests wait for a human,
	// kept current by the fleet stream. It opens a panel with their cards, and
	// the ones decided since this page was opened, so that a decision made in
	// another tab shows here as decided.
	const changes = getChanges();

	const count = $derived(changes.pending.length);
	// Until the list was read, the number is not known: nothing pretends it is 0.
	const known = $derived(changes.loaded);
	const label = $derived(
		!known
			? changes.loadProblem
				? 'Waiting for approval: not known, the list cannot be read'
				: 'Waiting for approval: not known yet'
			: count === 1
				? 'Waiting for approval: 1 change request'
				: `Waiting for approval: ${count} change requests`
	);
	const recent = $derived(changes.decided.slice(0, 10));

	let dialog: HTMLDialogElement | undefined = $state();
	let open = $state(false);

	function show() {
		open = true;
		dialog?.showModal();
	}

	function close() {
		dialog?.close();
	}
</script>

<button
	type="button"
	class="indicator"
	class:waiting={count > 0}
	onclick={show}
	aria-haspopup="dialog"
	aria-label={label}
	data-testid="approvals"
	data-count={known ? count : undefined}
	data-known={known ? '' : undefined}
>
	<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
		<path d="M8 1.5 14.5 4v4c0 3.6-2.8 5.8-6.5 6.5C4.3 13.8 1.5 11.6 1.5 8V4z" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linejoin="round" />
		{#if count > 0}<path d="M8 5v3.6M8 10.8v.4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />{/if}
	</svg>
	<span class="words">Waiting for approval</span>
	<span class="count" data-testid="approvals-count">{known ? count : changes.loadProblem ? '!' : '…'}</span>
</button>

<dialog
	bind:this={dialog}
	class="panel"
	aria-labelledby="approvals-title"
	onclose={() => (open = false)}
	data-testid="approvals-panel"
>
	<header class="head">
		<h2 id="approvals-title">Waiting for approval</h2>
		<button type="button" class="btn quiet small" onclick={close} data-testid="approvals-close">Close</button>
	</header>
	{#if open}
		{#if changes.loadProblem}
			<div class="problem" role="alert" data-testid="approvals-problem">
				<p>The change requests cannot be read: {describeProblem(changes.loadProblem)}</p>
				<button type="button" class="btn small" onclick={() => changes.load()}>Try again</button>
			</div>
		{/if}
		{#if !known && count === 0}
			{#if !changes.loadProblem}<p class="note" data-testid="approvals-loading">Reading the change requests…</p>{/if}
		{:else if count === 0}
			<p class="note" data-testid="approvals-none">Nothing waits for approval.</p>
		{:else}
			<ul class="cards" aria-label="Pending change requests">
				{#each changes.pending as change (change.id)}
					<li><ApprovalCard {change} /></li>
				{/each}
			</ul>
		{/if}
		{#if recent.length > 0}
			<h3 class="sub">Decided since this page was opened</h3>
			<ul class="cards" aria-label="Decided change requests">
				{#each recent as change (change.id)}
					<li><ApprovalCard {change} /></li>
				{/each}
			</ul>
		{/if}
	{/if}
</dialog>

<style>
	.indicator {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		height: 2rem;
		padding: 0 10px;
		font-size: 0.82rem;
		font-weight: 600;
		white-space: nowrap;
		color: var(--ink-2);
		background: transparent;
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
		cursor: pointer;
	}

	.indicator:hover {
		border-color: var(--line-strong);
	}

	.indicator.waiting {
		color: var(--ink);
		border-color: var(--ink-2);
	}

	.indicator.waiting svg {
		color: var(--warn);
	}

	.count {
		min-width: 1.4rem;
		padding: 0 5px;
		font-variant-numeric: tabular-nums;
		text-align: center;
		background: var(--raised);
		border-radius: 999px;
	}

	.waiting .count {
		color: var(--ink);
		box-shadow: inset 0 0 0 1px var(--ink-2);
	}

	/* Narrow: the count and the shape say it; the words stay for screen readers. */
	@media (max-width: 60rem) {
		.words {
			position: absolute;
			width: 1px;
			height: 1px;
			overflow: hidden;
			clip-path: inset(50%);
		}
	}

	.panel {
		width: min(46rem, 94vw);
		max-height: 86vh;
		padding: 0;
		color: var(--ink);
		background: var(--bg);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius);
	}

	.panel::backdrop {
		background: rgb(0 0 0 / 0.45);
	}

	.head {
		position: sticky;
		top: 0;
		z-index: 1;
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
		padding: 10px 14px;
		background: var(--surface);
		border-bottom: 1px solid var(--line);
	}

	h2 {
		font-size: 1rem;
	}

	.sub {
		margin: 14px 14px 6px;
		font-size: 0.78rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.cards {
		display: flex;
		flex-direction: column;
		gap: 10px;
		padding: 10px 14px;
	}

	.note {
		padding: 16px 14px;
		color: var(--ink-2);
	}

	.problem {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px 10px;
		margin: 10px 14px 0;
		padding: 5px 8px;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}
</style>
