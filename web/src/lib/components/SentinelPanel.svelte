<script lang="ts">
	import { tick } from 'svelte';
	import { formatWhen } from '#lib/format.ts';
	import { describeProblem } from '#lib/problem.ts';
	import { getAssistant, getSentinel, getSession } from '#lib/stores/context.ts';
	import { SENTINEL_RESULT_LABEL, validateInterval } from '#lib/stores/sentinel.svelte.ts';

	// In the header of every view: the sentinel, a scheduled run of the
	// assistant that triages the fleet. The button says whether it is on and
	// whether a run runs; it opens a panel with when it ran and runs next,
	// what its last run did, a link to that run's conversation (read-only, in
	// the dock), Run now for an operator, and the schedule for an admin. It
	// is kept current by `sentinel.updated` on the fleet stream.
	const sentinel = getSentinel();
	const session = getSession();
	const assistant = getAssistant();
	const uid = $props.id();

	const status = $derived(sentinel.status);
	const outcome = $derived(status?.lastOutcome);
	const runWhy = $derived(session.why('operator', 'Running the sentinel'));
	const scheduleWhy = $derived(session.why('admin', "Changing the sentinel's schedule"));

	let dialog: HTMLDialogElement | undefined = $state();
	let open = $state(false);
	/** The settings as typed; `undefined` while they follow the Factory. */
	let enabledTyped = $state<boolean>();
	let intervalTyped = $state<string>();
	let intervalError = $state<string>();
	let saved = $state(false);
	let intervalInput: HTMLInputElement | undefined = $state();

	const enabled = $derived(enabledTyped ?? status?.enabled ?? false);
	const intervalText = $derived(intervalTyped ?? (status ? String(status.intervalMinutes) : ''));
	const dirty = $derived(
		status !== undefined && (enabled !== status.enabled || intervalText.trim() !== String(status.intervalMinutes))
	);

	function show() {
		open = true;
		dialog?.showModal();
		void sentinel.load();
	}

	function close() {
		dialog?.close();
	}

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (!dirty || sentinel.saving) return;
		saved = false;
		const interval = validateInterval(intervalText);
		intervalError = interval.error;
		if (interval.value === undefined) {
			await tick();
			intervalInput?.focus();
			return;
		}
		const problem = await sentinel.save(enabled, interval.value);
		if (problem) {
			if (problem.field === 'intervalMinutes') intervalError = describeProblem(problem);
			return;
		}
		enabledTyped = undefined;
		intervalTyped = undefined;
		saved = true;
	}

	async function openRun() {
		const id = status?.sessionId;
		if (!id) return;
		close();
		assistant.open = true;
		await assistant.pick(id);
		await tick();
		document.getElementById('assistant-panel')?.querySelector<HTMLElement>('[data-testid="conversation-log"]')?.focus();
	}

	const at = (iso: string | undefined) => (iso ? formatWhen(new Date(iso)) : undefined);
</script>

<button
	type="button"
	class="indicator"
	onclick={show}
	aria-haspopup="dialog"
	aria-label="Sentinel: {status ? (status.running ? 'running now' : status.enabled ? `on, every ${status.intervalMinutes} minutes` : 'off') : 'not known yet'}"
	data-testid="sentinel"
	data-running={status?.running ? '' : undefined}
	data-enabled={status?.enabled ? '' : undefined}
>
	<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
		<circle cx="8" cy="8" r="6" fill="none" stroke="currentColor" stroke-width="1.6" />
		<path d="M8 4.5V8l2.4 1.6" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
	</svg>
	<span class="words">Sentinel</span>
	<span class="state" data-testid="sentinel-state">{status ? (status.running ? 'running' : status.enabled ? 'on' : 'off') : '…'}</span>
</button>

<dialog bind:this={dialog} class="panel" aria-labelledby="{uid}-title" onclose={() => (open = false)} data-testid="sentinel-panel">
	<header class="head">
		<h2 id="{uid}-title">Sentinel</h2>
		<button type="button" class="btn quiet small" onclick={close} data-testid="sentinel-close">Close</button>
	</header>
	{#if open}
		<div class="body">
			<p class="note">
				A scheduled run of the assistant: it finds the integrations that fail, are degraded or back up, looks at them, writes
				notes and proposes change requests. It never approves anything.
			</p>
			{#if sentinel.problem && !status}
				<div class="problem" role="alert" data-testid="sentinel-problem">
					<p>The sentinel cannot be read: {describeProblem(sentinel.problem)}</p>
					<button type="button" class="btn small" onclick={() => sentinel.load()}>Try again</button>
				</div>
			{:else if !status}
				<p class="note">Reading the sentinel…</p>
			{:else}
				<dl class="facts">
					<div>
						<dt>Schedule</dt>
						<dd data-testid="sentinel-schedule">{status.enabled ? `On, every ${status.intervalMinutes} minutes` : 'Off'}</dd>
					</div>
					<div>
						<dt>Now</dt>
						<dd data-testid="sentinel-running" role="status">{status.running ? 'A run is running' : 'Not running'}</dd>
					</div>
					<div>
						<dt>Last run</dt>
						<dd data-testid="sentinel-last">{at(status.lastRunAt) ?? 'Never'}</dd>
					</div>
					<div>
						<dt>Next run</dt>
						<dd data-testid="sentinel-next">{at(status.nextRunAt) ?? (status.enabled ? 'Not planned' : 'None while it is off')}</dd>
					</div>
				</dl>

				<section class="outcome" aria-labelledby="{uid}-outcome" data-testid="sentinel-outcome" data-result={outcome?.result}>
					<h3 id="{uid}-outcome">What the last run did</h3>
					{#if !outcome}
						<p class="note">No run has ended yet.</p>
					{:else}
						<p><strong data-testid="sentinel-result">{SENTINEL_RESULT_LABEL[outcome.result]}</strong>{#if outcome.detail}: <span data-testid="sentinel-detail">{outcome.detail}</span>{/if}</p>
						<p>
							{#if outcome.integrations.length === 0}
								It found no integration that needs a look.
							{:else}
								It found:
								{#each outcome.integrations as id, index (id)}{index > 0 ? ', ' : ' '}<a href="/i/{encodeURIComponent(id)}" data-testid="sentinel-found">{id}</a>{/each}.
							{/if}
						</p>
						<p data-testid="sentinel-wrote">
							{outcome.notes} {outcome.notes === 1 ? 'note' : 'notes'} written, {outcome.changes.length}
							{outcome.changes.length === 1 ? 'change request' : 'change requests'} proposed.
						</p>
					{/if}
					{#if status.sessionId}
						<p>
							<button type="button" class="btn small" onclick={openRun} data-testid="sentinel-open-run">Open the run's conversation</button>
						</p>
					{/if}
				</section>

				<div class="run">
					<button
						type="button"
						class="btn"
						onclick={() => sentinel.run()}
						aria-disabled={runWhy || status.running || sentinel.starting ? 'true' : undefined}
						aria-busy={sentinel.starting ? 'true' : undefined}
						aria-describedby={runWhy ? `${uid}-run-why` : undefined}
						disabled={Boolean(runWhy) || status.running || sentinel.starting}
						data-testid="sentinel-run"
					>
						{sentinel.starting ? 'Starting…' : status.running ? 'Running…' : 'Run now'}
					</button>
					{#if runWhy}<p class="why" id="{uid}-run-why" data-testid="sentinel-run-why">{runWhy}</p>{/if}
				</div>

				{#if sentinel.actionProblem}
					<div class="problem" role="alert" data-testid="sentinel-action-problem">
						<p>{describeProblem(sentinel.actionProblem)}</p>
						<button type="button" class="btn quiet small" onclick={() => sentinel.dismissProblem()}>Dismiss</button>
					</div>
				{/if}

				<form class="schedule" onsubmit={save} novalidate aria-labelledby="{uid}-schedule" data-testid="sentinel-form">
					<h3 id="{uid}-schedule">Schedule</h3>
					{#if scheduleWhy}<p class="why" data-testid="sentinel-schedule-why">{scheduleWhy}</p>{/if}
					<label class="check">
						<input
							type="checkbox"
							role="switch"
							checked={enabled}
							disabled={Boolean(scheduleWhy)}
							onchange={(event) => {
								enabledTyped = event.currentTarget.checked;
								saved = false;
							}}
							data-testid="sentinel-enabled"
						/>
						Run on a schedule
					</label>
					<div class="field">
						<label for="{uid}-interval">Every (minutes)</label>
						<input
							id="{uid}-interval"
							class="input"
							type="number"
							inputmode="numeric"
							min="5"
							max="1440"
							value={intervalText}
							readonly={Boolean(scheduleWhy)}
							oninput={(event) => {
								intervalTyped = event.currentTarget.value;
								intervalError = undefined;
								saved = false;
							}}
							aria-invalid={intervalError ? 'true' : undefined}
							aria-describedby={intervalError ? `${uid}-interval-error` : undefined}
							bind:this={intervalInput}
							data-testid="sentinel-interval"
						/>
						{#if intervalError}<p class="field-error" id="{uid}-interval-error" data-testid="sentinel-interval-error">{intervalError}</p>{/if}
					</div>
					{#if !scheduleWhy}
						<div class="actions">
							<button
								type="submit"
								class="btn small"
								aria-disabled={!dirty || sentinel.saving ? 'true' : undefined}
								aria-busy={sentinel.saving ? 'true' : undefined}
								data-testid="sentinel-save">{sentinel.saving ? 'Saving…' : 'Save schedule'}</button
							>
							<span class="done" role="status" data-testid="sentinel-saved">{saved ? 'Schedule saved.' : ''}</span>
						</div>
					{/if}
				</form>
			{/if}
		</div>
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

	.indicator[data-running] svg {
		color: var(--series);
	}

	.state {
		padding: 0 5px;
		font-size: 0.72rem;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		border: 1px solid var(--line);
		border-radius: 3px;
	}

	.indicator[data-running] .state,
	.indicator[data-enabled] .state {
		color: var(--ink);
		border-color: var(--line-strong);
	}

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
		width: min(36rem, 94vw);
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

	h3 {
		margin: 0 0 4px;
		font-size: 0.78rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.body {
		display: flex;
		flex-direction: column;
		gap: 14px;
		padding: 12px 14px 16px;
		font-size: 0.88rem;
	}

	.note,
	.why {
		font-size: 0.84rem;
		color: var(--ink-2);
	}

	.facts {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(9rem, 1fr));
		gap: 6px 14px;
	}

	dt {
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	dd {
		margin: 0;
	}

	.outcome {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding-top: 10px;
		border-top: 1px solid var(--line);
	}

	.outcome a {
		color: var(--ink);
	}

	.run {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px 10px;
	}

	.schedule {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding-top: 10px;
		border-top: 1px solid var(--line);
	}

	.check {
		display: inline-flex;
		align-items: center;
		gap: 8px;
	}

	.field {
		display: flex;
		flex-direction: column;
		gap: 2px;
		max-width: 12rem;
	}

	.field label {
		font-size: 0.78rem;
		color: var(--ink-2);
	}

	.field-error {
		padding: 2px 6px;
		font-size: 0.8rem;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.actions {
		display: flex;
		align-items: center;
		gap: 8px;
	}

	.done {
		font-size: 0.8rem;
		color: var(--ink-2);
	}

	.problem {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px 10px;
		padding: 5px 8px;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
		overflow-wrap: anywhere;
	}
</style>
