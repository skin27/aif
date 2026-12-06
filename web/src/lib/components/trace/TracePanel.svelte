<script lang="ts">
	import type { TraceStatus } from '#lib/api/types.ts';
	import { formatClock, formatWhen } from '#lib/format.ts';
	import { getDesign } from '#lib/stores/context.ts';
	import {
		STATUS_LABEL,
		STATUS_MEANING,
		TRACE_STATUSES,
		filterActive,
		formatDuration,
		gapSentence,
		instanceSentence,
		isBad,
		silentOf
	} from '#lib/trace/list.ts';
	import { OUTCOME_LABEL, flowPath, litSentence, type LitNode } from '#lib/trace/path.ts';
	import TraceStateNote from './TraceStateNote.svelte';

	// Trace mode's side: the executions, newest first, with their filters and
	// the live tail; the instances that did not answer, said plainly; and the
	// execution that is selected, with the flows its path went through.
	const design = getDesign();
	const trace = design.trace!;
	const uid = $props.id();

	const flows = $derived(design.content.graph?.flows ?? []);
	const selectedId = $derived(trace.selectedId);

	// The filter as typed; applied with Apply (or Enter).
	let status = $state<TraceStatus | ''>(trace.filter.status ?? '');
	let flow = $state(trace.filter.flow ?? '');
	let step = $state(trace.filter.step ?? '');
	let message = $state(trace.filter.message ?? '');
	const steps = $derived(flows.find((candidate) => candidate.id === flow)?.steps ?? []);

	let list: HTMLElement | undefined = $state();

	function apply(event: SubmitEvent) {
		event.preventDefault();
		trace.setFilter({ status: status || undefined, flow, step, message });
	}

	function clear() {
		status = '';
		flow = '';
		step = '';
		message = '';
		trace.setFilter({});
	}

	/** Up and down move between the executions; Home and End to the first and the last. */
	function keydown(event: KeyboardEvent) {
		if (!list) return;
		const links = [...list.querySelectorAll<HTMLAnchorElement>('a[data-row]')];
		const index = links.indexOf(document.activeElement as HTMLAnchorElement);
		let next: number | undefined;
		if (event.key === 'ArrowDown') next = index < 0 ? 0 : Math.min(links.length - 1, index + 1);
		else if (event.key === 'ArrowUp') next = index < 0 ? 0 : Math.max(0, index - 1);
		else if (event.key === 'Home') next = 0;
		else if (event.key === 'End') next = links.length - 1;
		const target = next === undefined ? undefined : links[next];
		if (!target) return;
		event.preventDefault();
		target.focus();
	}

	const LIVE_WORD = { off: 'Not following', connecting: 'Connecting', live: 'Live', reconnecting: 'Reconnecting' } as const;
	const path = $derived(trace.selected ? flowPath(trace.path) : new Map<string, LitNode>());
	const summary = $derived(trace.selectedSummary);
	const silent = $derived(silentOf(trace.instances, design.integration.detail?.tracing.profile));
</script>

<aside class="panel" aria-label="Executions" data-testid="trace-panel">
	<header class="head">
		<h2 id="{uid}-title">Executions</h2>
		<span class="live" data-live={trace.live} data-testid="trace-live">
			<svg viewBox="0 0 16 16" width="11" height="11" aria-hidden="true">
				{#if trace.live === 'live'}<circle cx="8" cy="8" r="5" fill="currentColor" />{:else}<circle cx="8" cy="8" r="5" fill="none" stroke="currentColor" stroke-width="2" stroke-dasharray="3 2.2" />{/if}
			</svg>
			{LIVE_WORD[trace.live]}
		</span>
		<button type="button" class="btn quiet small" onclick={() => trace.refresh()} disabled={trace.loading} aria-busy={trace.loading} data-testid="trace-refresh">Refresh</button>
	</header>

	<form class="filters" onsubmit={apply} aria-label="Filter the executions" data-testid="trace-filters">
		<label>
			<span>Status</span>
			<select class="input" bind:value={status} data-testid="filter-status">
				<option value="">Any</option>
				{#each TRACE_STATUSES as value (value)}<option {value}>{STATUS_LABEL[value]}</option>{/each}
			</select>
		</label>
		<label>
			<span>Flow</span>
			<select class="input" bind:value={flow} onchange={() => (step = '')} data-testid="filter-flow">
				<option value="">Any</option>
				{#each flows as candidate (candidate.id)}<option value={candidate.id}>{candidate.id}</option>{/each}
			</select>
		</label>
		<label>
			<span>Step</span>
			{#if flow}
				<select class="input" bind:value={step} data-testid="filter-step">
					<option value="">Any</option>
					{#each steps as candidate (candidate.id)}<option value={candidate.id}>{candidate.id}</option>{/each}
				</select>
			{:else}
				<input class="input" bind:value={step} placeholder="any" data-testid="filter-step" />
			{/if}
		</label>
		<label class="wide">
			<span>Message id</span>
			<input class="input" bind:value={message} maxlength="200" placeholder="any" data-testid="filter-message" />
		</label>
		<div class="filter-actions">
			<button type="submit" class="btn small" data-testid="filter-apply">Apply</button>
			{#if filterActive(trace.filter)}
				<button type="button" class="btn quiet small" onclick={clear} data-testid="filter-clear">Clear</button>
			{/if}
		</div>
	</form>

	{#if silent.note}
		<p class="quiet" role="status" data-testid="trace-profile-note">{silent.note}</p>
	{/if}
	{#if silent.unexplained.length > 0}
		<div class="silent" role="status" data-testid="trace-silent">
			<p><strong>Not every instance answered.</strong> The executions they hold are not listed.</p>
			<ul>
				{#each silent.unexplained as instance (instance.instance)}
					<li data-testid="trace-silent-instance" data-reason={instance.reason}>{instanceSentence(instance)}</li>
				{/each}
			</ul>
		</div>
	{/if}

	{#if selectedId}
		<section class="selected" aria-label="The execution selected" data-testid="trace-selected">
			{#if summary}
				<p class="sel-head">
					<span class="status" data-status={summary.status}>{STATUS_LABEL[summary.status]}</span>
					<code>{summary.messageId}</code>
					{#if summary.replayed}<span class="tag">replay</span>{/if}
				</p>
				<p class="quiet">
					Started in <code>{summary.flow}</code> on <code>{summary.instance}</code>{#if summary.version !== undefined}, v{summary.version}{/if};
					ended {formatWhen(new Date(summary.endedAt))}{#if summary.durationMs !== undefined}, after {formatDuration(summary.durationMs)}{/if}.
				</p>
				{#if summary.error}
					<p class="error" data-testid="trace-selected-error">{summary.failedAt ? `${summary.failedAt}: ` : ''}{summary.error}</p>
				{/if}
			{/if}
			{#if trace.selectedProblem}
				<TraceStateNote state={trace.selectedProblem} onretry={() => trace.retrySelected()} busy={trace.selectedLoading} testid="trace-selected-state" />
			{:else if trace.selectedLoading}
				<p class="quiet">Reading its transitions…</p>
			{:else if trace.selected}
				<p class="quiet" data-testid="trace-path-note">
					{trace.selected.transitions.length} transitions. The canvas lights its path{design.view.flow ? '' : ': the flows its message went through on its instance'}. Open a step to see its messages.
				</p>
				{#if trace.selected.truncated}<p class="warn">Cut at 1,000 transitions: the end may be missing.</p>{/if}
				{#if trace.selected.expiredBefore}<p class="warn" data-testid="trace-expired-before">Its first states expired: the path starts at the oldest the history kept.</p>{/if}
				<ul class="path" data-testid="trace-path">
					{#each [...path] as [id, node] (id)}
						<li data-flow={id} data-outcome={node.outcome}>
							<a href={design.href({ flow: id, step: undefined, select: undefined })} data-sveltekit-reset="false">{id}</a>
							<span class="quiet">{OUTCOME_LABEL[node.outcome]} · {litSentence(node, formatDuration)}</span>
						</li>
					{/each}
				</ul>
			{/if}
			<p><a href={design.href({ trace: undefined, step: undefined })} data-sveltekit-reset="false" data-testid="trace-deselect">Show no execution</a></p>
		</section>
	{/if}

	{#if trace.listProblem}
		<TraceStateNote state={trace.listProblem} onretry={() => trace.refresh()} busy={trace.loading} testid="trace-list-state" />
	{/if}

	<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
	<ul class="list" aria-label="Executions, newest first" bind:this={list} onkeydown={keydown} data-testid="trace-list">
		{#each trace.rows as row (row.key)}
			{#if row.kind === 'gap'}
				<li class="gap" data-testid="trace-gap" data-reason={row.gap.reason}>
					<span aria-hidden="true">⋯</span> {gapSentence(row.gap)}
				</li>
			{:else}
				{@const item = row.trace}
				<li>
					<a
						class="row"
						href={design.href({ trace: item.id })}
						aria-current={item.id === selectedId ? 'true' : undefined}
						data-row
						data-sveltekit-reset="false"
						data-testid="trace-row"
						data-id={item.id}
						data-status={item.status}
						title={STATUS_MEANING[item.status]}
					>
						<span class="line1">
							<span class="status" data-status={item.status}>
								<svg viewBox="0 0 16 16" width="11" height="11" aria-hidden="true">
									{#if isBad(item.status)}<path d="M5.1 1h5.8L15 5.1v5.8L10.9 15H5.1L1 10.9V5.1z" fill="currentColor" />{:else}<circle cx="8" cy="8" r="6" fill="currentColor" />{/if}
								</svg>
								{STATUS_LABEL[item.status]}
							</span>
							<code class="flow">{item.flow}</code>
							{#if item.replayed}<span class="tag">replay</span>{/if}
							<time class="when" datetime={item.endedAt}>{formatClock(new Date(item.endedAt))}</time>
						</span>
						<span class="line2">
							<code class="message">{item.messageId}</code>
							<span class="quiet">{formatDuration(item.durationMs)} · {item.instance}</span>
						</span>
						{#if item.error}
							<span class="row-error" data-testid="trace-row-error">{item.failedAt ? `${item.failedAt}: ` : ''}{item.error}</span>
						{/if}
					</a>
				</li>
			{/if}
		{:else}
			<li class="empty" data-testid="trace-empty">
				{#if !trace.loaded}
					Reading the executions…
				{:else if filterActive(trace.filter)}
					No execution matches the filter.
				{:else if design.integration.detail?.tracing.profile === 'off'}
					This integration records nothing: its trace profile is off. Change it in the Config tab of Design mode.
				{:else}
					No execution has ended yet, or the history holds none. New ones appear here as they end.
				{/if}
			</li>
		{/each}
	</ul>
	{#if trace.loaded && !trace.complete && silent.unexplained.length === 0 && !silent.note}
		<p class="quiet">The list may be missing executions: an instance did not answer.</p>
	{/if}
</aside>

<style>
	.panel {
		display: flex;
		flex-direction: column;
		gap: 8px;
		min-width: 0;
		min-height: 0;
		padding: 10px 12px;
		overflow-y: auto;
		background: var(--surface);
		border-left: 1px solid var(--line);
	}

	.head {
		display: flex;
		align-items: center;
		gap: 10px;
	}

	h2 {
		flex: 1;
		font-size: 1rem;
	}

	.live {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		font-size: 0.8rem;
		font-weight: 600;
	}

	.live svg {
		color: var(--idle);
	}

	.live[data-live='live'] svg {
		color: var(--ok);
	}

	.live[data-live='reconnecting'] svg {
		color: var(--warn);
	}

	.filters {
		display: grid;
		grid-template-columns: repeat(3, minmax(0, 1fr));
		gap: 4px 8px;
		align-items: end;
	}

	.filters label {
		display: flex;
		flex-direction: column;
		gap: 1px;
		min-width: 0;
		font-size: 0.75rem;
		color: var(--ink-2);
	}

	.filters .wide {
		grid-column: 1 / 3;
	}

	.filter-actions {
		display: flex;
		gap: 4px;
	}

	.silent {
		padding: 6px 8px;
		font-size: 0.82rem;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.selected {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 8px 10px;
		background: var(--well);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius-s);
	}

	.sel-head {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 6px;
	}

	.path {
		display: flex;
		flex-direction: column;
		gap: 2px;
		font-size: 0.84rem;
	}

	.path a {
		font-family: var(--mono);
		color: var(--ink);
	}

	.quiet {
		font-size: 0.8rem;
		color: var(--ink-2);
	}

	.warn {
		padding: 2px 6px;
		font-size: 0.8rem;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.error,
	.row-error {
		display: block;
		padding: 2px 6px;
		font-family: var(--mono);
		font-size: 0.74rem;
		overflow-wrap: anywhere;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.row-error {
		display: -webkit-box;
		overflow: hidden;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 2;
		line-clamp: 2;
	}

	.list {
		display: flex;
		flex-direction: column;
		gap: 3px;
	}

	.row {
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding: 5px 8px;
		color: var(--ink);
		text-decoration: none;
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.row:hover {
		border-color: var(--line-strong);
	}

	/* The selected one: ink and a heavy frame, not a colour. */
	.row[aria-current='true'] {
		border-color: var(--ink);
		box-shadow: inset 3px 0 0 var(--ink);
		background: var(--raised);
	}

	.line1,
	.line2 {
		display: flex;
		align-items: baseline;
		gap: 6px;
		min-width: 0;
	}

	.status {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		font-size: 0.8rem;
		font-weight: 700;
	}

	.status svg {
		color: var(--ok);
	}

	.status[data-status='failed'] svg,
	.status[data-status='rollback_failed'] svg {
		color: var(--bad);
	}

	.status[data-status='handled'] svg,
	.status[data-status='rolled_back'] svg {
		color: var(--warn);
	}

	.flow,
	.message {
		overflow: hidden;
		font-size: 0.78rem;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.when {
		margin-left: auto;
		font-size: 0.78rem;
		font-variant-numeric: tabular-nums;
		color: var(--ink-2);
	}

	.tag {
		padding: 0 4px;
		font-size: 0.64rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--ink-2);
		border-radius: 3px;
	}

	.gap {
		padding: 4px 8px;
		font-size: 0.8rem;
		font-style: italic;
		color: var(--ink-2);
		border: 1px dashed var(--line-strong);
		border-radius: var(--radius-s);
	}

	.empty {
		padding: 10px 4px;
		font-size: 0.85rem;
		color: var(--ink-2);
	}
</style>
