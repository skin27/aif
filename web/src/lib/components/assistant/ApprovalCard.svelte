<script module lang="ts">
	import type { Capability, ChangeStatus } from '#lib/api/types.ts';

	export const CHANGE_STATUS_LABEL: Record<ChangeStatus, string> = {
		pending: 'Waiting for approval',
		executed: 'Executed',
		failed: 'Failed',
		rejected: 'Rejected',
		stale: 'Stale'
	};

	const capabilityKey = (capability: Capability) =>
		`${capability.kind}\u0000${capability.target}\u0000${capability.flow ?? ''}\u0000${capability.step ?? ''}`;

	/** The capabilities, each marked when the deployed version does not have it. */
	export function markCapabilities(all: readonly Capability[], added: readonly Capability[]) {
		const isNew = new Set(added.map(capabilityKey));
		const listed = all.map((capability) => ({ capability, added: isNew.has(capabilityKey(capability)) }));
		const known = new Set(all.map(capabilityKey));
		for (const capability of added) if (!known.has(capabilityKey(capability))) listed.push({ capability, added: true });
		return listed;
	}
</script>

<script lang="ts">
	import { tick, untrack } from 'svelte';
	import type { ChangeRequest } from '#lib/api/types.ts';
	import DiagnosticList from '#lib/components/design/DiagnosticList.svelte';
	import DiffLines from '#lib/components/design/DiffLines.svelte';
	import StateBadge from '#lib/components/StateBadge.svelte';
	import { describeProblem } from '#lib/problem.ts';
	import { scaleFacts } from '#lib/scaling.ts';
	import { STATE_LABEL } from '#lib/states.ts';
	import { decisionsOf, rationaleCaption, requesterText } from '#lib/roles.ts';
	import { getChanges, getFleet, getSession } from '#lib/stores/context.ts';
	import { hrefOf } from '#lib/design/view.ts';
	import { entrySentence } from '#lib/trace/replay.svelte.ts';

	/** An opaque trace id, short enough to read. */
	const shortId = (id: string) => (id.length > 16 ? `${id.slice(0, 12)}…` : id);

	// A change request as the human decides on it: what it would do, why the
	// assistant proposes it (in its words, as text), what the integration is
	// now, and for a deploy the versions, the diff, the validation, the tests
	// and the capabilities, the new ones marked. Approve sends the hash of the
	// change as rendered here; Reject takes a reason. The same change may show
	// in the chat and in the panel at once: ids are this card's own.
	interface Props {
		change: ChangeRequest;
	}

	let { change }: Props = $props();

	const changes = getChanges();
	const fleet = getFleet();
	const session = getSession();
	// What this page may do with it: an approver decides any; an operator
	// withdraws only what the assistant proposed in their own conversation.
	const may = $derived(decisionsOf(session.info, change));
	const uid = $props.id();
	const ids = { title: `${uid}-title`, reason: `${uid}-reason` };

	const review = $derived(change.review);
	const summary = $derived(fleet.get(change.integration));
	const name = $derived(summary?.name ?? change.integration);
	const busy = $derived(changes.busy(change.id));
	const problem = $derived(changes.problem(change.id));
	const pending = $derived(change.status === 'pending');
	const capabilities = $derived(markCapabilities(review.capabilities, review.capabilitiesAdded));
	const failures = $derived((review.tests?.results ?? []).filter((result) => !result.passed));
	const target = $derived(change.kind === 'play' ? 'running' : change.kind === 'stop' ? 'stopped' : undefined);
	const replaySet = $derived(Object.entries(change.replay?.set ?? {}));
	// For a scale: the replicas from and to, and the class and bounds, as the Factory reviewed them.
	const scale = $derived(change.kind === 'scale' ? scaleFacts(change) : undefined);

	let rejecting = $state(false);
	let reason = $state('');
	let reasonBox: HTMLTextAreaElement | undefined = $state();
	let rejectButton: HTMLButtonElement | undefined = $state();
	let card: HTMLElement | undefined = $state();
	let outcome: HTMLElement | undefined = $state();
	let problemBox: HTMLElement | undefined = $state();

	// What the human first saw of it here. A proposal is fixed once made; if
	// what is shown changes all the same, the card says so before Approve.
	// The diff is left out: it is read later, and is not a change of the proposal.
	const proposalOf = (shown: ChangeRequest) =>
		JSON.stringify([shown.payloadHash, shown.title, { ...shown.review, diff: undefined }]);
	const seen = untrack(() => proposalOf(change));
	const changedSinceSeen = $derived(pending && proposalOf(change) !== seen);

	// The list and the fleet stream leave the diff out: it is read when asked for.
	const whole = $derived(changes.whole(change.id));
	let diffFailed = $state(false);

	async function readDiff() {
		if (review.diff || whole) return;
		diffFailed = false;
		const read = await changes.fetch(change.id);
		if (!read) diffFailed = true;
	}

	/** After a decision made here, the focus goes to what came of it. */
	async function focusAfterDecision() {
		await tick();
		if (changes.problem(change.id)) problemBox?.focus();
		else if (outcome) outcome.focus();
		else card?.focus();
	}

	async function approve() {
		// The hash of the change as this card renders it.
		await changes.approve(change.id, change.payloadHash);
		await focusAfterDecision();
	}

	async function startReject() {
		rejecting = true;
		await tick();
		reasonBox?.focus();
	}

	async function cancelReject() {
		rejecting = false;
		reason = '';
		await tick();
		rejectButton?.focus();
	}

	async function reject(event: SubmitEvent) {
		event.preventDefault();
		await changes.reject(change.id, reason);
		rejecting = false;
		reason = '';
		await focusAfterDecision();
	}

	const decidedAt = $derived(change.decidedAt ? new Date(change.decidedAt) : undefined);
</script>

<article
	class="card"
	data-testid="approval-card"
	data-change={change.id}
	data-status={change.status}
	aria-labelledby={ids.title}
	tabindex="-1"
	bind:this={card}
>
	<header class="head">
		<h3 id={ids.title} data-testid="card-title">{change.title}</h3>
		<span class="status" data-testid="card-status">
			<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
				{#if change.status === 'pending'}
					<circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="2" /><path d="M8 5v3.3l2 1.4" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" />
				{:else if change.status === 'executed'}
					<path d="m3 8.5 3.2 3L13 4.5" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round" />
				{:else if change.status === 'rejected'}
					<circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="2" /><path d="m4.3 11.7 7.4-7.4" stroke="currentColor" stroke-width="2" />
				{:else if change.status === 'stale'}
					<path d="M2 8a6 6 0 1 0 2-4.5M2 2.5V6h3.5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
				{:else}
					<path d="m4 4 8 8m0-8-8 8" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" />
				{/if}
			</svg>
			{CHANGE_STATUS_LABEL[change.status]}
		</span>
	</header>

	<p class="by" data-testid="card-requested-by" data-kind={change.requestedBy?.kind}>Proposed by {requesterText(change)}</p>

	<dl class="facts">
		<div>
			<dt>Now</dt>
			<dd data-testid="card-state">
				{#if summary}
					<StateBadge state={summary.state} still />
					<span class="muted">
						{name}, v{summary.version} deployed{#if scale}{#if summary.desiredState === 'running'}, {summary.replicas.ready} of {summary.replicas.desired}
								ready{/if}{#if scale.from !== undefined}, {scale.from} {scale.from === 1 ? 'instance' : 'instances'} wanted{/if}{/if}
					</span>
				{:else}
					<StateBadge state={review.state} still />
					<span class="muted">{name}, when it was proposed</span>
				{/if}
			</dd>
		</div>
		{#if target}
			<div>
				<dt>Would be</dt>
				<dd data-testid="card-target">{STATE_LABEL[target]}</dd>
			</div>
		{/if}
		{#if change.kind === 'play' && review.toVersion !== undefined}
			<div>
				<dt>Version</dt>
				<dd data-testid="card-versions">v{review.toVersion}, deployed</dd>
			</div>
		{/if}
		{#if change.kind === 'deploy'}
			<div>
				<dt>Version</dt>
				<dd data-testid="card-versions">
					{review.fromVersion !== undefined ? `v${review.fromVersion}` : 'nothing deployed'}
					<span aria-hidden="true">→</span><span class="sr-only">to</span>
					v{review.toVersion ?? change.version}
				</dd>
			</div>
		{/if}
		{#if scale}
			<div>
				<dt>Instances</dt>
				<dd data-testid="card-replicas">
					{scale.from ?? '?'}
					<span aria-hidden="true">→</span><span class="sr-only">to</span>
					{scale.to ?? '?'}
				</dd>
			</div>
			<div>
				<dt>Scaling</dt>
				<dd data-testid="card-scaling">
					{#if scale.scaling}
						{scale.scaling.class === 'singleton' ? 'Singleton' : 'Scalable'},
						{scale.scaling.minReplicas} to {scale.scaling.maxReplicas}
					{:else}
						<span class="absent">Not in the review</span>
					{/if}
				</dd>
			</div>
		{/if}
	</dl>

	{#if scale?.singleton}
		<!-- Said plainly: the reason names a flow and a step of the document, as text. -->
		<p class="plain" data-testid="card-singleton">{scale.singleton}</p>
	{/if}
	{#if scale?.outside}
		<p class="plain" data-testid="card-outside">
			{scale.to} is outside the bounds shown ({scale.scaling?.minReplicas} to {scale.scaling?.maxReplicas}): the Factory would refuse it.
		</p>
	{/if}

	{#if change.kind === 'replay'}
		<!-- What would be replayed, and the dry run the Factory made when it was proposed: an approval replays exactly that. -->
		<section class="section" data-testid="card-replay" aria-label="What would be replayed">
			<h4>Replay</h4>
			{#if change.replay}
				<p>
					The message of execution
					<a href={hrefOf({ id: change.integration, mode: 'trace', trace: change.replay.traceId, tab: 'config' })} data-testid="card-replay-trace"><code>{shortId(change.replay.traceId)}</code></a>
					from state <code>{change.replay.state}</code>{#if change.replay.from}, entering at step <code>{change.replay.from}</code>{#if change.replay.after} (after it){/if}{/if}.
				</p>
				{#if replaySet.length > 0}
					<ul class="capabilities" data-testid="card-replay-set">
						{#each replaySet as [name, value] (name)}
							<li>
								<span class="new">set</span> <code>{name}</code>
								{#if value === '***'}
									<!-- A value from a payload, hidden from a reader without access to payloads: never shown as a value. -->
									<span class="muted" data-testid="card-replay-hidden">value hidden: it needs access to payloads</span>
								{:else}
									<span class="target">{value}</span>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
				{#if change.replay.unset?.length}
					<ul class="capabilities" data-testid="card-replay-unset">
						{#each change.replay.unset as name (name)}
							<li><span class="new">remove</span> <code>{name}</code></li>
						{/each}
					</ul>
				{/if}
				{#if replaySet.length === 0 && !change.replay.unset?.length}<p class="muted" data-testid="card-replay-unchanged">No header is changed.</p>{/if}
				<p class="muted">The body is not changed: the assistant sets or removes headers only.</p>
			{:else}
				<p class="absent">The change request does not say what it replays.</p>
			{/if}
		</section>
		<section class="section" data-testid="card-dry-run" aria-label="The dry run">
			<h4>Dry run</h4>
			{#if review.dryRun}
				<p data-testid="card-dry-run-entry">{entrySentence(review.dryRun)} Message <code>{review.dryRun.messageId}</code>.</p>
				{#each review.dryRun.warnings ?? [] as warning, index (index)}
					<p class="plain" data-testid="card-dry-run-warning">Warning: {warning}</p>
				{/each}
				{#if review.dryRun.skipped}<p class="plain" data-testid="card-dry-run-skipped">Skipped: {review.dryRun.skipped}</p>{/if}
				{#if review.dryRun.error}<p class="plain" data-testid="card-dry-run-error">Cannot replay: {review.dryRun.error}</p>{/if}
			{:else}
				<p class="absent" data-testid="card-dry-run-none">The review holds no dry run.</p>
			{/if}
		</section>
	{/if}

	{#if change.rationale}
		<figure class="rationale">
			<figcaption>{rationaleCaption(change)}</figcaption>
			<blockquote data-testid="card-rationale">{change.rationale}</blockquote>
		</figure>
	{/if}

	{#if change.kind === 'deploy' || change.kind === 'play'}
		{#if change.kind === 'deploy'}
			{#if review.diff || !whole}
				<details class="section" data-testid="card-diff" ontoggle={(event) => event.currentTarget.open && readDiff()}>
					<summary>Diff {#if review.diff}<span class="muted">+{review.diff.added} −{review.diff.removed}</span>{/if}</summary>
					{#if review.diff}
						{#if review.diff.truncated}
							<p class="muted" data-testid="card-diff-truncated">
								Cut at {review.diff.lines.length} lines; in all {review.diff.added} added and {review.diff.removed} removed.
							</p>
						{/if}
						<DiffLines diff={review.diff} />
					{:else if diffFailed}
						<p class="muted" role="alert" data-testid="card-diff-problem">
							The diff cannot be read.
							<button type="button" class="btn quiet small" onclick={readDiff}>Try again</button>
						</p>
					{:else}
						<p class="muted" data-testid="card-diff-reading">Reading the diff…</p>
					{/if}
				</details>
			{:else}
				<p class="section muted" data-testid="card-diff-none">No diff: nothing is deployed yet, or both versions are equal.</p>
			{/if}
		{/if}

		{#if review.validation}
			<section class="section" data-testid="card-validation" aria-label="Validation">
				<h4>Validation</h4>
				<p>
					{review.validation.valid ? 'Valid' : 'Not valid'}{#if review.validation.error}: {review.validation.error}{/if}
				</p>
				{#if review.validation.diagnostics.length > 0}
					<DiagnosticList diagnostics={review.validation.diagnostics} label="Diagnostics of v{review.toVersion ?? change.version}" />
				{/if}
			</section>
		{:else}
			<section class="section" data-testid="card-validation" aria-label="Validation">
				<h4>Validation</h4>
				<p class="absent">No validation was run.</p>
			</section>
		{/if}

		{#if change.kind === 'play'}
			<!-- A start runs what is deployed: there is no test report for it. -->
		{:else if review.tests}
			<section class="section" data-testid="card-tests" aria-label="Tests">
				<h4>Tests</h4>
				{#if review.tests.total === 0}
					<p class="muted">The document has no tests.</p>
				{:else}
					<p data-testid="card-test-counts">
						{review.tests.passed} passed, {review.tests.failed} failed, of {review.tests.total}
					</p>
					{#if failures.length > 0}
						<ul class="failures">
							{#each failures as result, index (index)}
								<li data-testid="card-test-failure">
									<span class="mark" aria-hidden="true">✗</span>
									<strong>{result.name}</strong>{#if result.flow}{' '}<span class="muted">in {result.flow}</span>{/if}
									{#each result.failures ?? [] as failure, failureIndex (failureIndex)}
										<span class="failure">{failure}</span>
									{/each}
								</li>
							{/each}
						</ul>
					{/if}
				{/if}
			</section>
		{:else}
			<section class="section" data-testid="card-tests" aria-label="Tests">
				<h4>Tests</h4>
				<p class="absent" data-testid="card-tests-none">No test report.</p>
			</section>
		{/if}

		<section class="section" data-testid="card-capabilities" aria-label="Capabilities">
			<h4>Capabilities</h4>
			{#if capabilities.length === 0}
				<p class="muted">It touches nothing outside its process.</p>
			{:else}
				<p class="muted">
					{review.capabilitiesAdded.length === 0
						? 'None is new compared with the deployed version.'
						: `${review.capabilitiesAdded.length} new compared with the deployed version.`}
				</p>
				<ul class="capabilities">
					{#each capabilities as { capability, added }, index (index)}
						<li data-testid="card-capability" data-new={added ? '' : undefined}>
							{#if added}<span class="new">new</span>{/if}
							<code>{capability.kind}</code>
							<span class="target">{capability.target}</span>
							{#if capability.flow}<span class="muted">{capability.step ? `${capability.flow} / ${capability.step}` : capability.flow}</span>{/if}
						</li>
					{/each}
				</ul>
			{/if}
		</section>
	{/if}

	{#if changedSinceSeen}
		<p class="changed" role="status" data-testid="card-changed">
			This proposal changed since you opened it. Read it again before you decide.
		</p>
	{/if}

	{#if problem}
		<div class="problem" role="alert" tabindex="-1" bind:this={problemBox} data-testid="card-problem">
			<p>
				{problem.decision === 'approve' ? 'Not approved' : 'Not rejected'}: {describeProblem(problem)}
			</p>
			<button type="button" class="btn quiet small" onclick={() => changes.dismissProblem(change.id)}>Dismiss</button>
		</div>
	{/if}

	{#if pending}
		{#if !may.approve && may.approveWhy}
			<p class="muted" data-testid="approve-why">{may.approveWhy}{may.withdraw ? ' You can withdraw it: the assistant proposed it in your conversation.' : ''}</p>
		{/if}
		{#if !may.approve && !may.reject}
			<!-- Nothing to decide here: the reason above says why. -->
		{:else if rejecting}
			<form class="reject" onsubmit={reject}>
				<label for={ids.reason}>{may.withdraw ? 'Why withdraw it?' : 'Why not?'} <span class="muted">(optional, the assistant is told)</span></label>
				<textarea
					id={ids.reason}
					class="input"
					rows="2"
					maxlength="500"
					bind:value={reason}
					bind:this={reasonBox}
					onkeydown={(event) => {
						if (event.key === 'Escape') {
							event.preventDefault();
							void cancelReject();
						}
					}}
					data-testid="reject-reason"
				></textarea>
				<div class="actions">
					<button type="button" class="btn quiet" onclick={cancelReject}>Cancel</button>
					<button type="submit" class="btn" disabled={busy !== undefined} aria-busy={busy === 'reject'} data-testid="confirm-reject">{may.withdraw ? 'Withdraw' : 'Reject'}</button>
				</div>
			</form>
		{:else}
			<div class="actions">
				{#if may.reject}
					<button
						type="button"
						class="btn"
						bind:this={rejectButton}
						onclick={startReject}
						disabled={busy !== undefined}
						data-testid="reject"
					>
						{may.withdraw ? 'Withdraw…' : 'Reject…'}
					</button>
				{/if}
				{#if may.approve}
					<button
						type="button"
						class="btn primary"
						onclick={approve}
						disabled={busy !== undefined}
						aria-busy={busy === 'approve'}
						data-testid="approve"
					>
						{busy === 'approve' ? 'Approving…' : 'Approve'}
					</button>
				{/if}
			</div>
		{/if}
	{:else}
		<p class="outcome" tabindex="-1" bind:this={outcome} data-testid="card-outcome">
			{CHANGE_STATUS_LABEL[change.status]}{decidedAt ? ` at ${decidedAt.toLocaleTimeString('en-GB')}` : ''}{change.outcome ? `: ${change.outcome}` : '.'}
		</p>
		{#if change.decidedBy}
			<p class="by" data-testid="card-decided-by">Decided by {change.decidedBy.name}</p>
		{/if}
	{/if}
</article>

<style>
	.card {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 10px 11px;
		font-size: 0.85rem;
		background: var(--surface);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius);
	}

	.card[data-status='pending'] {
		border-color: var(--ink-2);
		box-shadow: inset 3px 0 0 var(--warn);
	}

	.head {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		justify-content: space-between;
		gap: 4px 10px;
	}

	h3 {
		font-size: 0.92rem;
		font-weight: 650;
		margin: 0;
		overflow-wrap: anywhere;
	}

	h4 {
		margin: 0 0 2px;
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.status {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		font-size: 0.78rem;
		font-weight: 650;
		white-space: nowrap;
	}

	.status svg {
		color: var(--idle);
	}

	[data-status='pending'] .status svg {
		color: var(--warn);
	}

	[data-status='executed'] .status svg {
		color: var(--ok);
	}

	[data-status='failed'] .status svg,
	[data-status='stale'] .status svg {
		color: var(--bad);
	}

	.facts {
		display: flex;
		flex-wrap: wrap;
		gap: 4px 16px;
		margin: 0;
	}

	.facts div {
		display: flex;
		align-items: baseline;
		gap: 6px;
	}

	dt {
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	dd {
		display: inline-flex;
		align-items: baseline;
		gap: 5px;
		margin: 0;
	}

	.muted {
		color: var(--ink-2);
	}

	.rationale {
		margin: 0;
	}

	figcaption {
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	blockquote {
		margin: 2px 0 0;
		padding: 2px 0 2px 8px;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		border-left: 2px solid var(--line-strong);
	}

	.section {
		margin: 0;
	}

	details > summary {
		font-weight: 600;
		cursor: pointer;
	}

	details[open] > summary {
		margin-bottom: 4px;
	}

	.failures,
	.capabilities {
		display: flex;
		flex-direction: column;
		gap: 3px;
	}

	.failures li {
		overflow-wrap: anywhere;
	}

	.mark {
		color: var(--bad);
		font-weight: 700;
	}

	.failure {
		display: block;
		padding-left: 14px;
		font-family: var(--mono);
		font-size: 0.76rem;
		white-space: pre-wrap;
	}

	.capabilities li {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 2px 6px;
	}

	.target {
		font-family: var(--mono);
		font-size: 0.8rem;
		overflow-wrap: anywhere;
	}

	/* A word, framed: never colour alone. */
	.new {
		padding: 0 5px;
		font-size: 0.68rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--ink);
		border-radius: 3px;
	}

	.problem {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px 10px;
		padding: 5px 8px;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.problem p {
		flex: 1;
		min-width: 10rem;
	}

	.actions {
		display: flex;
		justify-content: flex-end;
		gap: 8px;
	}

	.reject {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.reject label {
		font-size: 0.82rem;
	}

	.reject textarea {
		font-family: var(--font);
	}

	.absent {
		font-weight: 600;
	}

	.plain {
		padding: 4px 8px;
		font-weight: 600;
		overflow-wrap: anywhere;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.changed {
		padding: 5px 8px;
		font-weight: 600;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.card:focus-visible,
	.outcome:focus-visible,
	.problem:focus-visible {
		outline-offset: 2px;
	}

	.outcome {
		font-weight: 600;
		overflow-wrap: anywhere;
	}

	.by {
		font-size: 0.8rem;
		color: var(--ink-2);
		overflow-wrap: anywhere;
	}
</style>
