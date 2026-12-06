<script lang="ts">
	import type { Problem, Revision } from '#lib/api/types.ts';
	import { formatClock } from '#lib/format.ts';
	import { getDesign, getFleet } from '#lib/stores/context.ts';
	import { tick } from 'svelte';
	import { describeProblem } from '#lib/problem.ts';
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
	const running = $derived((fleet.get(integration.id)?.desiredState ?? integration.detail?.desiredState) === 'running');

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
	{#if running}
		<p>The running runtime is replaced: the old one drains and stops, and the new one starts with version {asked}. Counts are kept.</p>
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
