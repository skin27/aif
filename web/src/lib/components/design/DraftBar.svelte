<script lang="ts">
	import type { Problem } from '#lib/api/types.ts';
	import { changeCount } from '#lib/design/shown.ts';
	import { getDesign, getFleet, getUi } from '#lib/stores/context.ts';
	import Confirm from './Confirm.svelte';
	import { goToDiagnostic, placeOf } from './focus.ts';

	// Above the canvas: what is shown and what can be done with it. Without a
	// draft, the version and its deployment; with one, its base, its changes,
	// whether it is valid, Save and Discard.
	const design = getDesign();
	const fleet = getFleet();
	const ui = getUi();

	const draftStore = $derived(design.draft);
	const draft = $derived(draftStore.draft);
	const shown = $derived(design.shown);
	const integration = $derived(design.integration);
	const latest = $derived(integration.latest);
	const deployed = $derived(integration.deployed);
	const summary = $derived(fleet.get(integration.id));
	const running = $derived((summary?.desiredState ?? integration.detail?.desiredState) === 'running');

	const showingDraft = $derived(shown.revision === 'draft' && draft !== undefined);
	const errors = $derived(draft ? draft.validation.diagnostics.filter((d) => d.severity === 'error') : []);
	const warnings = $derived(draft ? draft.validation.diagnostics.filter((d) => d.severity === 'warning') : []);
	const valid = $derived(draft?.validation.valid ?? false);
	const changes = $derived(draft?.changes);
	const changed = $derived(changeCount(changes));
	const removedSteps = $derived(
		(changes?.steps ?? []).filter((step) => step.change === 'removed' && !changes?.flowsRemoved.includes(step.flow))
	);
	const next = $derived((latest ?? draft?.baseVersion ?? 0) + 1);

	let message = $state('');
	let confirmDiscard = $state(false);
	let confirmDeploy = $state(false);
	let deployProblem = $state.raw<Problem>();
	let savedAs = $state<number>();

	async function save() {
		if (!valid || draftStore.busy) return;
		const version = await draftStore.save(message.trim() || undefined);
		if (!version) return;
		message = '';
		savedAs = version.number;
		integration.remember(version);
		await integration.loadVersions();
		// The new version is the latest: it is what is shown now.
		design.go({ rev: undefined }, { replace: true });
	}

	async function discard() {
		if (await draftStore.discard()) design.go({ rev: undefined }, { replace: true });
	}

	async function deploy() {
		if (typeof shown.revision !== 'number') return;
		deployProblem = await integration.deploy(shown.revision);
	}

	const problem = $derived(draftStore.problem);
</script>

<section class="bar" aria-label="Draft" data-testid="draft-bar" data-draft={showingDraft ? '' : undefined}>
	{#if showingDraft && draft}
		<div class="row">
			<p class="what">
				<strong>Draft</strong>
				<span>on v{draft.baseVersion}</span>
				<span class="count" data-testid="change-count">{changed} {changed === 1 ? 'change' : 'changes'}</span>
				{#if valid}
					<span class="validity ok" data-testid="validity">
						<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="m3 8.5 3 3 7-7" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" /></svg>
						Valid{warnings.length > 0 ? `, ${warnings.length} ${warnings.length === 1 ? 'warning' : 'warnings'}` : ''}
					</span>
				{:else}
					<span class="validity bad" data-testid="validity">
						<svg viewBox="0 0 16 16" width="13" height="13" aria-hidden="true"><path d="M5.1 1h5.8L15 5.1v5.8L10.9 15H5.1L1 10.9V5.1z" fill="currentColor" /></svg>
						{errors.length > 0 ? `${errors.length} ${errors.length === 1 ? 'error' : 'errors'}` : 'Not valid'}
					</span>
				{/if}
				{#if draftStore.busy}<span class="busy" aria-live="polite">Saving changes…</span>{/if}
			</p>

			<form
				class="save"
				onsubmit={(event) => {
					event.preventDefault();
					void save();
				}}
			>
				<label class="sr-only" for="save-message">Message for version {next}</label>
				<input
					id="save-message"
					class="input"
					type="text"
					maxlength="500"
					placeholder="What changed (optional)"
					bind:value={message}
					data-testid="save-message"
				/>
				<button
					type="submit"
					class="btn primary"
					disabled={!valid || draftStore.busy}
					title={valid ? undefined : 'A draft with errors cannot be saved'}
					data-testid="save"
				>
					Save as v{next}
				</button>
				<button type="button" class="btn quiet" onclick={() => (confirmDiscard = true)} disabled={draftStore.busy} data-testid="discard">
					Discard
				</button>
			</form>
		</div>

		{#if draft.validation.error}
			<p class="line bad-line">{draft.validation.error}</p>
		{/if}
		{#if errors.length > 0 || warnings.length > 0}
			<ul class="diagnostics" aria-label="Problems of the draft" data-testid="draft-diagnostics">
				{#each [...errors, ...warnings] as diagnostic, index (index)}
					<li>
						<button type="button" class="diagnostic" data-severity={diagnostic.severity} onclick={() => goToDiagnostic(design, ui, diagnostic)}>
							<span class="severity">{diagnostic.severity}</span>
							<span class="message">{diagnostic.message}</span>
							<span class="place">{placeOf(diagnostic)}</span>
						</button>
					</li>
				{/each}
			</ul>
		{/if}
		{#if changes && (changes.flowsRemoved.length > 0 || removedSteps.length > 0)}
			<p class="line" data-testid="removed">
				Removed:
				{#each changes.flowsRemoved as flow (flow)}<span class="removed">flow <code>{flow}</code></span>{/each}
				{#each removedSteps as step (step.flow + '/' + step.step)}<span class="removed">step <code>{step.flow} / {step.step}</code></span>{/each}
			</p>
		{/if}
	{:else if typeof shown.revision === 'number'}
		<div class="row">
			<p class="what">
				<strong>Version {shown.revision}</strong>
				{#if shown.revision === deployed}
					<span class="tag" data-testid="deployed-tag">deployed</span>
				{:else}
					<span>not deployed</span>
				{/if}
				{#if shown.revision === latest}<span>latest</span>{/if}
				{#if !shown.editable}
					<span class="tag readonly" data-testid="read-only">read-only</span>
				{/if}
			</p>
			<div class="save">
				{#if draft}
					<a class="btn" href={design.href({ rev: undefined })}>Show the draft (on v{draft.baseVersion})</a>
				{:else if shown.editable}
					<span class="hint">Change an option or the source to start a draft.</span>
				{/if}
				<button
					type="button"
					class="btn"
					disabled={shown.revision === deployed || integration.deploying !== undefined}
					onclick={() => (confirmDeploy = true)}
					data-testid="deploy-shown"
				>
					{integration.deploying === shown.revision ? 'Deploying…' : `Deploy v${shown.revision}`}
				</button>
			</div>
		</div>
		{#if savedAs === shown.revision}
			<p class="line" role="status">Saved as version {savedAs}. It is not deployed yet.</p>
		{/if}
	{:else}
		<div class="row"><p class="what">Loading…</p></div>
	{/if}

	{#if problem}
		<div class="problem" role="alert" data-testid="draft-problem" data-kind={problem.kind}>
			<p>
				{#if problem.action === 'save' && problem.kind === 'stale'}
					<strong>Not saved: another version was saved since this draft was made from v{draft?.baseVersion}.</strong>
					<span>{problem.title}{problem.detail ? `: ${problem.detail}` : ''}</span>
					<span>Discard the draft and make the change again on the latest version.</span>
				{:else if problem.action === 'save' && problem.kind === 'unchanged'}
					<strong>Nothing to save: the draft does not differ from v{draft?.baseVersion}.</strong>
					<span>Discard it, or change something first.</span>
				{:else}
					<strong>{problem.title}</strong>
					{#if problem.detail}<span>{problem.detail}</span>{/if}
				{/if}
			</p>
			{#if problem.diagnostics?.length}
				<ul class="diagnostics">
					{#each problem.diagnostics as diagnostic, index (index)}
						<li>
							<button type="button" class="diagnostic" data-severity={diagnostic.severity} onclick={() => goToDiagnostic(design, ui, diagnostic)}>
								<span class="severity">{diagnostic.severity}</span>
								<span class="message">{diagnostic.message}</span>
								<span class="place">{placeOf(diagnostic)}</span>
							</button>
						</li>
					{/each}
				</ul>
			{/if}
			<div class="problem-actions">
				{#if problem.action === 'save' && (problem.kind === 'stale' || problem.kind === 'unchanged')}
					<button type="button" class="btn" onclick={() => (confirmDiscard = true)} data-testid="problem-discard">Discard the draft</button>
				{/if}
				<button type="button" class="btn quiet small" onclick={() => draftStore.dismissProblem()}>Dismiss</button>
			</div>
		</div>
	{/if}

	{#if deployProblem}
		<div class="problem" role="alert" data-testid="deploy-problem">
			<p><strong>The deploy did not work: {deployProblem.title}</strong>{#if deployProblem.detail}<span>{deployProblem.detail}</span>{/if}</p>
			<div class="problem-actions">
				<button type="button" class="btn quiet small" onclick={() => (deployProblem = undefined)}>Dismiss</button>
			</div>
		</div>
	{/if}
</section>

<Confirm bind:open={confirmDiscard} title="Discard the draft?" confirm="Discard" onconfirm={discard} testid="confirm-discard">
	<p>Every change of the draft is lost. The saved versions stay as they are.</p>
</Confirm>

<Confirm
	bind:open={confirmDeploy}
	title="Deploy version {typeof shown.revision === 'number' ? shown.revision : ''}?"
	confirm="Deploy"
	onconfirm={deploy}
	testid="confirm-deploy"
>
	{#if running}
		<p>The running runtime is replaced: the old one drains and stops, and the new one starts with this version. Counts are kept.</p>
	{:else}
		<p>The integration is stopped: only the deployed version changes. It runs this version at the next Play.</p>
	{/if}
</Confirm>

<style>
	.bar {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 7px 16px;
		background: var(--surface);
		border-bottom: 1px solid var(--line);
	}

	.bar[data-draft] {
		border-left: 4px solid var(--series);
	}

	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 8px 16px;
	}

	.what {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px 12px;
		font-size: 0.9rem;
	}

	.what > span {
		color: var(--ink-2);
	}

	.what .count,
	.what .validity {
		color: var(--ink);
		font-weight: 600;
	}

	.validity {
		display: inline-flex;
		align-items: center;
		gap: 4px;
	}

	.validity.ok svg {
		color: var(--ok);
	}

	.validity.bad svg {
		color: var(--bad);
	}

	.tag {
		padding: 0 6px;
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--ink) !important;
		border: 1px solid var(--line-strong);
		border-radius: 4px;
	}

	.tag.readonly {
		border-style: dashed;
	}

	.busy {
		font-style: italic;
	}

	.save {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px;
	}

	.save .input {
		width: 16rem;
	}

	.hint {
		font-size: 0.85rem;
		color: var(--ink-2);
	}

	.line {
		font-size: 0.85rem;
		color: var(--ink-2);
	}

	.bad-line {
		color: var(--ink);
	}

	.removed {
		margin-left: 8px;
	}

	.diagnostics {
		display: flex;
		flex-direction: column;
		gap: 2px;
		max-height: 7.5rem;
		overflow-y: auto;
	}

	.diagnostic {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 2px 10px;
		width: 100%;
		padding: 3px 6px;
		font-size: 0.84rem;
		text-align: left;
		background: transparent;
		border: 1px solid transparent;
		border-radius: 4px;
		cursor: pointer;
	}

	.diagnostic:hover {
		border-color: var(--line-strong);
		background: var(--raised);
	}

	.severity {
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
	}

	.diagnostic[data-severity='error'] .severity::before {
		content: '■ ';
		color: var(--bad);
	}

	.diagnostic[data-severity='warning'] .severity::before {
		content: '▲ ';
		color: var(--warn);
	}

	.message {
		overflow-wrap: anywhere;
	}

	.place {
		font-family: var(--mono);
		font-size: 0.76rem;
		color: var(--ink-2);
	}

	.problem {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-start;
		justify-content: space-between;
		gap: 6px 12px;
		padding: 6px 8px;
		font-size: 0.85rem;
		background: var(--bad-wash);
		border: 1px solid color-mix(in srgb, var(--bad) 60%, var(--line));
		border-radius: 4px;
	}

	.problem p {
		display: flex;
		flex-direction: column;
		gap: 2px;
		overflow-wrap: anywhere;
	}

	.problem .diagnostics {
		flex-basis: 100%;
	}

	.problem-actions {
		display: flex;
		gap: 6px;
	}
</style>
