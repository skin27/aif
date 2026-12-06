<script lang="ts">
	import { untrack } from 'svelte';
	import type { TraceMessage } from '#lib/api/types.ts';
	import { describeProblem } from '#lib/problem.ts';
	import { getApi, getAssistant, getDesign, getSession } from '#lib/stores/context.ts';
	import { prefillFrom, type SandboxPrefill } from '#lib/trace/forms.ts';
	import { formatDuration } from '#lib/trace/list.ts';
	import { lockedHeaders } from '#lib/trace/message.ts';
	import { OUTCOME_LABEL, stepPath, stepTransitions, transitionLabel } from '#lib/trace/path.ts';
	import { ReplayFlow } from '#lib/trace/replay.svelte.ts';
	import { formatClock } from '#lib/format.ts';
	import MessageDiffView from './MessageDiffView.svelte';
	import ReplayPanel from './ReplayPanel.svelte';
	import SandboxDialog from './SandboxDialog.svelte';
	import TraceMessageView from './TraceMessageView.svelte';
	import TraceStateNote from './TraceStateNote.svelte';

	// The inspector of a step of the selected execution: its input (the
	// parent state) on the left, its output (the state) on the right, a diff
	// toggle, headers under the body. Without access to payloads it says so
	// and offers nothing that needs it; the transitions are still shown.
	// From here: Replay, Edit and replay, Run in sandbox, and sharing the
	// input or the output with the assistant.
	interface Props {
		flow: string;
		step: string;
	}

	let { flow, step }: Props = $props();

	const api = getApi();
	const design = getDesign();
	const session = getSession();
	const assistant = getAssistant();
	const trace = design.trace!;
	const uid = $props.id();

	const traceId = $derived(trace.selectedId);
	const transitions = $derived(stepTransitions(trace.path, flow, step));
	const lit = $derived(stepPath(trace.path, flow).get(step));
	let chosen = $state<string>();
	const stateId = $derived(chosen && transitions.some((transition) => transition.state === chosen) ? chosen : transitions.at(-1)?.state);
	const transition = $derived(transitions.find((candidate) => candidate.state === stateId));

	const noPayloads = $derived(session.whyPayloads('Reading the messages of an execution'));
	const entry = $derived(traceId && stateId ? trace.stateOf(traceId, stateId) : undefined);
	const value = $derived(entry?.value);
	const input = $derived<TraceMessage | undefined>(value?.parent?.message);
	const output = $derived<TraceMessage | undefined>(value?.message);

	$effect(() => {
		const id = traceId;
		const state = stateId;
		if (!id || !state || noPayloads) return;
		untrack(() => void trace.loadState(id, state));
	});

	let diff = $state(false);
	let replay = $state.raw<ReplayFlow>();
	// A replay belongs to its state: another state closes it.
	$effect(() => {
		void stateId;
		untrack(() => (replay = undefined));
	});
	let sandboxOpen = $state(false);
	let sandboxPrefill = $state.raw<SandboxPrefill>();
	let shareStatus = $state<{ side: 'state' | 'parent'; text: string; ok: boolean }>();
	let retrying = $state(false);

	const replayWhy = $derived(session.why('operator', 'Replaying'));
	/**
	 * What a replay sends: the step again on its input (its parent state, and
	 * the step as `from`), or for a step with no parent (the message came over
	 * a wire) its own state, continuing after it. The ids are the transition's:
	 * a plain Replay needs no payload.
	 */
	const target = $derived(
		transition?.parent ? { state: transition.parent, from: step, message: input } : transition ? { state: transition.state, from: undefined, message: output } : undefined
	);
	const editWhy = $derived(
		session.whyPayloads('Edit and replay', 'operator') ??
			(value && !target?.message ? 'Edit and replay starts from the input of the step, which cannot be read here.' : undefined)
	);
	const shareWhy = $derived(
		session.whyPayloads('Sharing a message with the assistant', 'operator') ??
			(assistant.available === false ? 'Sharing needs the assistant, which is not available.' : undefined)
	);
	const sandboxWhy = $derived(session.why('operator', 'Running a flow in the sandbox'));

	function startReplay(edit: boolean) {
		if (!traceId || !target) return;
		replay = new ReplayFlow({
			api,
			integration: design.integration.id,
			traceId,
			state: target.state,
			from: target.from,
			edit,
			input: edit ? target.message : undefined
		});
	}

	function openSandbox() {
		sandboxPrefill = input && !noPayloads ? prefillFrom(input) : undefined;
		sandboxOpen = true;
	}

	async function share(side: 'state' | 'parent') {
		if (!traceId || !stateId) return;
		shareStatus = undefined;
		const problem = await assistant.share({ integration: design.integration.id, traceId, state: stateId, side });
		shareStatus = problem
			? { side, ok: false, text: `Not shared: ${describeProblem(problem)}` }
			: { side, ok: true, text: `Shared the ${side === 'parent' ? 'input' : 'output'} with the assistant, in your conversation.` };
	}

	async function retry() {
		if (!traceId || !stateId) return;
		retrying = true;
		await trace.loadState(traceId, stateId, true);
		retrying = false;
	}

	function close() {
		design.go({ step: undefined }, { replace: true });
	}
</script>

<section class="inspector" aria-labelledby="{uid}-title" data-testid="inspector" data-step={step}>
	<header class="head">
		<div class="names">
			<h3 id="{uid}-title" tabindex="-1">Step <code>{step}</code> of flow <code>{flow}</code></h3>
			{#if lit}
				<p class="facts" data-testid="inspector-facts">
					<span data-testid="inspector-outcome" data-outcome={lit.outcome}>{OUTCOME_LABEL[lit.outcome]}</span>
					· {formatDuration(lit.durationMs)} · {formatClock(new Date(lit.time))}
				</p>
			{/if}
		</div>
		{#if transitions.length > 1}
			<label class="pick">
				<span class="quiet">State</span>
				<select class="input" value={stateId} onchange={(event) => (chosen = event.currentTarget.value)} data-testid="inspector-state">
					{#each transitions as candidate (candidate.state)}
						<option value={candidate.state}>{transitionLabel(candidate.status)} at {formatClock(new Date(candidate.time))}</option>
					{/each}
				</select>
			</label>
		{/if}
		<button type="button" class="btn quiet small" onclick={close} data-testid="inspector-close">Close</button>
	</header>

	{#if !transition}
		<p class="quiet" data-testid="inspector-off-path">The execution did not pass this step.</p>
	{:else}
		{#if transition.error}
			<!-- The runtime's words: text, never markup. -->
			<p class="failure" data-testid="inspector-error"><span class="word">{transitionLabel(transition.status)}</span> {transition.error}</p>
		{/if}

		{#if noPayloads}
			<div class="no-access" role="status" data-testid="inspector-no-access">
				<p><strong>No payloads here.</strong> {noPayloads}</p>
				<p class="quiet">The path, the times, the statuses and the errors above are what can be shown without it.</p>
			</div>
		{:else if !entry || entry.loading}
			<p class="quiet" data-testid="inspector-loading">Reading the message…</p>
		{:else if entry.problem}
			<TraceStateNote state={entry.problem} onretry={retry} busy={retrying} testid="inspector-state-note" />
		{:else if value}
			<div class="toolbar">
				<button
					type="button"
					class="btn small"
					aria-pressed={diff}
					disabled={!input}
					onclick={() => (diff = !diff)}
					data-testid="inspector-diff-toggle">{diff ? 'Show input and output' : 'Show what changed'}</button
				>
			</div>
			{#if diff && input && output}
				<MessageDiffView before={input} after={output} />
			{:else}
				<div class="split">
					<section class="side" aria-label="Input" data-testid="inspector-input">
						<h4>Input <span class="quiet">the message as it entered the step{value.parent ? `, state ${value.parent.state}` : ''}</span></h4>
						{#if !value.parent}
							<p class="quiet" data-testid="input-none">No input: the message came into this step from outside the integration.</p>
						{:else if value.parent.error}
							<p class="state-word" data-testid="input-state" data-kind={value.parent.error}>
								<strong>{value.parent.error === 'expired' ? 'Expired' : 'Not found'}</strong>:
								{value.parent.error === 'expired' ? "the input was dropped from the instance's history." : 'the history has no such state.'}
							</p>
						{:else if input}
							<TraceMessageView message={input} testid="input-message" />
							{#if !shareWhy}
								<button type="button" class="btn small" onclick={() => share('parent')} disabled={assistant.sharing} data-testid="share-input">Share the input with the assistant</button>
							{/if}
						{/if}
						{#if shareStatus?.side === 'parent'}<p class="status" role="status" data-ok={shareStatus.ok ? '' : undefined} data-testid="share-status">{shareStatus.text}</p>{/if}
					</section>
					<section class="side" aria-label="Output" data-testid="inspector-output">
						<h4>Output <span class="quiet">{transition.status === 'failed' ? 'the message as it was when the step failed' : 'the message the step made'}, state {value.state}</span></h4>
						{#if output}
							<TraceMessageView message={output} testid="output-message" />
							{#if !shareWhy}
								<button type="button" class="btn small" onclick={() => share('state')} disabled={assistant.sharing} data-testid="share-output">Share the output with the assistant</button>
							{/if}
						{/if}
						{#if shareStatus?.side === 'state'}<p class="status" role="status" data-ok={shareStatus.ok ? '' : undefined} data-testid="share-status">{shareStatus.text}</p>{/if}
					</section>
				</div>
			{/if}
			{#if shareWhy}<p class="quiet" data-testid="share-why">{shareWhy}</p>{/if}
		{/if}

		<div class="actions" data-testid="inspector-actions">
			{#if !replayWhy}
				<button type="button" class="btn" onclick={() => startReplay(false)} data-testid="replay">Replay</button>
			{/if}
			{#if !replayWhy && !editWhy}
				<button type="button" class="btn" onclick={() => startReplay(true)} disabled={!value} data-testid="edit-replay">Edit and replay</button>
			{/if}
			{#if !sandboxWhy}
				<button type="button" class="btn" onclick={openSandbox} data-testid="run-sandbox">Run in sandbox</button>
			{/if}
		</div>
		{#if replayWhy || editWhy || sandboxWhy}
			<ul class="why" data-testid="inspector-why">
				{#if replayWhy}<li>{replayWhy}</li>{:else if editWhy}<li>{editWhy}</li>{/if}
				{#if sandboxWhy && sandboxWhy !== replayWhy}<li>{sandboxWhy}</li>{/if}
			</ul>
		{/if}

		{#if replay}
			{#key replay}
				<ReplayPanel
					{replay}
					locked={replay.edit && target?.message ? lockedHeaders(target.message) : []}
					hrefOf={(id) => design.href({ trace: id })}
					onclose={() => (replay = undefined)}
					onreplayed={() => void trace.refresh()}
				/>
			{/key}
		{/if}
	{/if}
</section>

<SandboxDialog bind:open={sandboxOpen} {flow} prefill={sandboxPrefill} />

<style>
	.inspector {
		display: flex;
		flex-direction: column;
		gap: 8px;
		min-height: 0;
		padding: 10px 14px 16px;
		overflow-y: auto;
		background: var(--surface);
		border-top: 2px solid var(--line-strong);
	}

	.head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px 14px;
	}

	.names {
		flex: 1;
		min-width: 0;
	}

	h3 {
		margin: 0;
		font-size: 1rem;
	}

	h4 {
		margin: 0 0 4px;
		font-size: 0.85rem;
	}

	.facts {
		font-size: 0.82rem;
		color: var(--ink-2);
		font-variant-numeric: tabular-nums;
	}

	[data-testid='inspector-outcome'] {
		font-weight: 700;
		color: var(--ink);
	}

	.pick {
		display: inline-flex;
		align-items: center;
		gap: 6px;
	}

	.pick select {
		width: auto;
	}

	.quiet {
		font-size: 0.82rem;
		font-weight: 400;
		color: var(--ink-2);
	}

	.failure {
		padding: 4px 8px;
		font-family: var(--mono);
		font-size: 0.8rem;
		overflow-wrap: anywhere;
		background: var(--bad-wash);
		border-left: 3px solid var(--bad);
	}

	.word {
		padding: 0 4px;
		font-family: var(--font);
		font-size: 0.66rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--ink-2);
		border-radius: 3px;
	}

	.no-access {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 8px 10px;
		background: var(--well);
		border: 1px dashed var(--line-strong);
		border-radius: var(--radius-s);
	}

	.toolbar {
		display: flex;
		gap: 8px;
	}

	.split {
		display: grid;
		grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
		gap: 14px;
	}

	@media (max-width: 60rem) {
		.split {
			grid-template-columns: minmax(0, 1fr);
		}
	}

	.side {
		display: flex;
		flex-direction: column;
		gap: 6px;
		min-width: 0;
	}

	.side > .btn {
		align-self: flex-start;
	}

	.state-word {
		padding: 4px 8px;
		font-size: 0.84rem;
		background: var(--well);
		border: 1px dashed var(--line-strong);
		border-radius: var(--radius-s);
	}

	.status {
		font-size: 0.82rem;
		padding: 2px 6px;
		border-left: 2px solid var(--bad);
	}

	.status[data-ok] {
		border-left-color: var(--ok);
	}

	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: 8px;
	}

	.why {
		font-size: 0.82rem;
		color: var(--ink-2);
	}
</style>
