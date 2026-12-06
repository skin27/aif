<script lang="ts">
	import type { Problem, Revision } from '#lib/api/types.ts';
	import { formatClock, formatWhen } from '#lib/format.ts';
	import { getDesign, getFleet } from '#lib/stores/context.ts';
	import { tick } from 'svelte';
	import { describeProblem } from '#lib/problem.ts';
	import {
		ROLLOUT_PHASE_LABEL,
		progressSentence,
		rolloutOf,
		rolloutProgress,
		scalingOf
	} from '#lib/scaling.ts';
	import Confirm from './Confirm.svelte';
	import DiagnosticList from './DiagnosticList.svelte';
	import DiffView from './DiffView.svelte';

	// Version: every version, newest first, the deployed one marked, a Deploy
	// for each, and the diff between any two revisions, the draft included.
	const design = getDesign();
	const fleet = getFleet();

	const integration = $derived(design.integration);
	const versions = $derived(integration.versions);
	const draft = $derived(design.draft.draft);
	const summary = $derived(fleet.get(integration.id) ?? integration.detail);
	const running = $derived(summary?.desiredState === 'running');
	const scaling = $derived(scalingOf(summary));

	// The rollout under way, or the last one: one that did not complete stays
	// until the next deploy; one that completed is remembered by the page.
	const rollout = $derived(fleet.rollout(integration.id) ?? rolloutOf(integration.detail));
	const progress = $derived(rolloutProgress(rollout, summary?.replicas, integration.detail?.instances));

	const revisions = $derived<Revision[]>([...(draft ? ['draft'] : []), ...versions.map((v) => String(v.number))]);

	// The default pair: what the draft changes, else what the latest version changed.
	const defaultTo = $derived<Revision | undefined>(draft ? 'draft' : versions[0] ? String(versions[0].number) : undefined);
	const defaultFrom = $derived<Revision | undefined>(
		draft ? String(draft.baseVersion) : versions[1] ? String(versions[1].number) : defaultTo
	);

	let from = $state<Revision>();
	let to = $state<Revision>();
	// A choice that is no longer there falls back to the default.
	const pickedFrom = $derived(from && revisions.includes(from) ? from : defaultFrom);
	const pickedTo = $derived(to && revisions.includes(to) ? to : defaultTo);

	let asked = $state<number>();
	let confirming = $state(false);
	let problem = $state.raw<Problem>();

	function label(revision: Revision): string {
		return revision === 'draft' ? `Draft (on v${draft?.baseVersion ?? '?'})` : `v${revision}`;
	}

	async function deploy() {
		if (asked === undefined) return;
		const version = asked;
		problem = await integration.deploy(version);
		// Its Deploy button is disabled now: the focus goes to the version.
		await tick();
		if (design.alive) document.getElementById(`version-${version}`)?.focus();
	}

	function when(iso: string): string {
		const date = new Date(iso);
		return `${date.toISOString().slice(0, 10)} ${formatClock(date)}`;
	}
</script>

{#if rollout}
	<section class="rollout" aria-labelledby="rollout-title" data-testid="rollout" data-phase={rollout.phase}>
		<h3 id="rollout-title">{rollout.phase === 'progressing' ? 'Rollout under way' : 'Last rollout'}</h3>
		<dl class="rollout-facts">
			<div>
				<dt>Phase</dt>
				<dd data-testid="rollout-phase">{ROLLOUT_PHASE_LABEL[rollout.phase]}</dd>
			</div>
			<div>
				<dt>Versions</dt>
				<dd data-testid="rollout-versions">
					{rollout.fromVersion !== undefined ? `v${rollout.fromVersion}` : 'nothing'}
					<span aria-hidden="true">→</span><span class="sr-only">to</span>
					v{rollout.toVersion}
				</dd>
			</div>
			<div>
				<dt>Started</dt>
				<dd><time datetime={rollout.startedAt}>{formatWhen(new Date(rollout.startedAt))}</time></dd>
			</div>
			{#if rollout.endedAt}
				<div>
					<!-- A completed rollout leaves the summary: its end is when this page saw that. -->
					<dt>{rollout.phase === 'complete' && rolloutOf(summary) === undefined ? 'Seen complete' : 'Ended'}</dt>
					<dd data-testid="rollout-ended"><time datetime={rollout.endedAt}>{formatWhen(new Date(rollout.endedAt))}</time></dd>
				</div>
			{/if}
		</dl>
		{#if progress}
			<p class="rolling" data-testid="rollout-progress-text">{progressSentence(progress)}</p>
		{/if}
		{#if rollout.reason}
			<!-- It may quote a runtime's error: text, never markup. -->
			<p class="error" data-testid="rollout-why">{rollout.reason}</p>
		{/if}
		{#if rollout.phase === 'reverted'}
			<p class="note">The Factory deployed v{rollout.fromVersion ?? '?'} again. This stays here until the next deploy.</p>
		{:else if rollout.phase === 'failed'}
			<p class="note">There was no version to go back to. This stays here until the next deploy.</p>
		{/if}
	</section>
{/if}

<section aria-labelledby="versions-title">
	<h3 id="versions-title">Versions</h3>
	{#if !integration.loaded}
		<p class="note">Loading…</p>
	{:else}
		<ol class="versions" data-testid="versions">
			{#each versions as version (version.number)}
				<li data-testid="version" data-number={version.number} data-deployed={version.deployed ? '' : undefined}>
					<div class="line">
						<strong id="version-{version.number}" tabindex="-1">v{version.number}</strong>
						{#if version.deployed}
							<span class="tag" data-testid="deployed-mark">
								<svg viewBox="0 0 16 16" width="11" height="11" aria-hidden="true"><circle cx="8" cy="8" r="5" fill="currentColor" /></svg>
								deployed
							</span>
						{/if}
						<span class="meta">{when(version.createdAt)} · {version.author} · {version.flowCount} {version.flowCount === 1 ? 'flow' : 'flows'}</span>
					</div>
					{#if version.message}<p class="message">{version.message}</p>{/if}
					<div class="actions">
						<a class="btn small quiet" href={design.href({ rev: String(version.number) })}>Show</a>
						<button
							type="button"
							class="btn small"
							disabled={version.deployed || integration.deploying !== undefined}
							onclick={() => {
								asked = version.number;
								confirming = true;
							}}
							data-testid="deploy-version"
						>
							{integration.deploying === version.number ? 'Deploying…' : `Deploy v${version.number}`}
						</button>
					</div>
				</li>
			{/each}
		</ol>
	{/if}
	{#if problem}
		<div class="error" role="alert" data-testid="deploy-problem">
			<p>The deploy did not work: {describeProblem(problem)}</p>
			{#if problem.diagnostics?.length}
				<DiagnosticList diagnostics={problem.diagnostics} label="Why the version was refused" testid="deploy-diagnostics" />
			{/if}
		</div>
	{/if}
</section>

<section aria-labelledby="diff-title" class="diff">
	<h3 id="diff-title">Compare</h3>
	{#if revisions.length < 2}
		<p class="note">There is one revision only: nothing to compare yet.</p>
	{:else}
		<div class="pick">
			<label>
				From
				<select class="input" value={pickedFrom} onchange={(event) => (from = event.currentTarget.value)} data-testid="diff-from">
					{#each revisions as revision (revision)}<option value={revision}>{label(revision)}</option>{/each}
				</select>
			</label>
			<label>
				To
				<select class="input" value={pickedTo} onchange={(event) => (to = event.currentTarget.value)} data-testid="diff-to">
					{#each revisions as revision (revision)}<option value={revision}>{label(revision)}</option>{/each}
				</select>
			</label>
		</div>
		{#if pickedFrom && pickedTo}
			{#key `${pickedFrom}..${pickedTo}..${draft?.updatedAt ?? ''}`}
				<DiffView from={pickedFrom} to={pickedTo} />
			{/key}
		{/if}
	{/if}
</section>

<Confirm
	bind:open={confirming}
	title="Deploy version {asked ?? ''}?"
	confirm="Deploy"
	onconfirm={deploy}
	testid="confirm-deploy-version"
>
	{#if running && scaling?.class === 'scalable'}
		<p>
			The instances are replaced one at a time with version {asked}: a new one starts, and once it is ready an old one
			drains and stops. If version {asked} is not ready in time, the Factory deploys the version before it again. Counts are
			kept.
		</p>
	{:else if running}
		<p>
			The running instance is replaced: the old one drains and stops, and the new one starts with version {asked}. If it is
			not ready in time, the Factory deploys the version before it again. Counts are kept.
		</p>
	{:else}
		<p>The integration is stopped: only the deployed version changes.</p>
	{/if}
</Confirm>

<style>
	h3 {
		margin: 0 0 8px;
		font-size: 0.9rem;
	}

	.note {
		font-size: 0.85rem;
		color: var(--ink-2);
	}

	.versions {
		display: flex;
		flex-direction: column;
		gap: 6px;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.versions li {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 7px 9px;
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.versions li[data-deployed] {
		border-color: var(--line-strong);
		box-shadow: inset 3px 0 0 var(--ok);
	}

	.line {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 10px;
	}

	.tag {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		padding: 0 6px;
		font-size: 0.74rem;
		font-weight: 600;
		border: 1px solid var(--line-strong);
		border-radius: 4px;
	}

	.tag svg {
		color: var(--ok);
	}

	.meta {
		font-size: 0.76rem;
		color: var(--ink-2);
	}

	.message {
		font-size: 0.85rem;
		overflow-wrap: anywhere;
	}

	.actions {
		display: flex;
		gap: 6px;
	}

	.error {
		margin-top: 6px;
		padding: 4px 8px;
		font-size: 0.82rem;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.diff {
		margin-top: 18px;
	}

	.rollout {
		display: flex;
		flex-direction: column;
		gap: 6px;
		margin-bottom: 16px;
		padding-bottom: 12px;
		border-bottom: 1px solid var(--line);
	}

	.rollout h3 {
		margin: 0;
	}

	.rollout-facts {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(6.5rem, 1fr));
		gap: 4px 12px;
	}

	.rollout-facts dt {
		font-size: 0.68rem;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.rollout-facts dd {
		margin: 0;
		font-size: 0.84rem;
		font-variant-numeric: tabular-nums;
	}

	.rolling {
		padding: 3px 8px;
		font-size: 0.84rem;
		border-left: 2px dashed var(--series);
	}

	.error {
		overflow-wrap: anywhere;
	}

	.pick {
		display: flex;
		gap: 8px;
		margin-bottom: 8px;
	}

	.pick label {
		display: flex;
		flex: 1;
		flex-direction: column;
		gap: 2px;
		font-size: 0.78rem;
		color: var(--ink-2);
	}
</style>
