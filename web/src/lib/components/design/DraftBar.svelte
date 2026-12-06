<script lang="ts">
	import { tick } from 'svelte';
	import type { Problem } from '#lib/api/types.ts';
	import { ungrantableOf, ungrantableWarning } from '#lib/capabilities.ts';
	import CapabilityList from '#lib/components/CapabilityList.svelte';
	import { changeCount } from '#lib/design/shown.ts';
	import { describeProblem } from '#lib/problem.ts';
	import { getDesign, getFleet, getUi } from '#lib/stores/context.ts';
	import Confirm from './Confirm.svelte';
	import DiagnosticList from './DiagnosticList.svelte';
	import { goToDiagnostic } from './focus.ts';

	// Above the canvas: what is shown and what can be done with it. Without a
	// draft, the version and its deployment; with one, its base, its changes,
	// whether it is valid, Save and Discard. Until it is known whether there
	// is a draft, it says so, and nothing is offered as if there were none.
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
	let deployedNow = $state<number>();
	let savedAs = $state<number>();
	let retrying = $state(false);
	let heading: HTMLElement | undefined = $state();
	let savedStatus: HTMLElement | undefined = $state();

	/** Puts the focus on `target` once the bar shows it, while the user is still here. */
	async function focusLater(stillHere: () => boolean, target: () => HTMLElement | undefined) {
		await tick();
		if (stillHere()) target()?.focus();
	}

	async function save() {
		// Queued behind an edit on its way; the Factory validates again.
		if (!valid || draftStore.saving) return;
		const stillHere = design.here();
		const version = await draftStore.save(message.trim() || undefined);
		if (!version) return;
		message = '';
		savedAs = version.number;
		integration.remember(version);
		await integration.loadVersions();
		if (!stillHere()) return;
		// The new version is the latest: it is what is shown now.
		design.go({ rev: undefined }, { replace: true });
		await focusLater(() => design.alive, () => savedStatus);
	}

	async function discard() {
		const stillHere = design.here();
		if (!(await draftStore.discard()) || !stillHere()) return;
		design.go({ rev: undefined }, { replace: true });
		await focusLater(() => design.alive, () => heading);
	}

	async function deploy() {
		if (typeof shown.revision !== 'number') return;
		const version = shown.revision;
		const stillHere = design.here();
		deployProblem = await integration.deploy(version);
		deployedNow = deployProblem ? undefined : version;
		// The Deploy button is disabled now: the focus goes to the bar.
		await focusLater(stillHere, () => heading);
	}

	async function retry() {
		retrying = true;
		await draftStore.retry();
		retrying = false;
	}

	const problem = $derived(draftStore.problem);
	const denied = $derived(design.denied);
	/** What the sandbox cannot grant of the draft (valid ones only), and of the version shown. */
	const draftUngrantable = $derived(draft?.validation.valid ? (draft.ungrantable ?? []) : []);
	const shownUngrantable = $derived(design.version?.ungrantable ?? []);
</script>

<section class="bar" aria-labelledby="draft-bar-heading" data-testid="draft-bar" data-draft={showingDraft ? '' : undefined}>
	{#if !draftStore.loaded}
		<div class="row">
			<p class="what">
				<strong id="draft-bar-heading" tabindex="-1" bind:this={heading}>Draft</strong>
				{#if problem?.action === 'load'}
					<span data-testid="draft-unknown">Whether there is a draft cannot be read: {describeProblem(problem)}. It is tried again by itself.</span>
				{:else}
					<span>Checking for a draft…</span>
				{/if}
			</p>
			{#if problem?.action === 'load'}
				<div class="save">
					<button type="button" class="btn" onclick={retry} disabled={retrying} data-testid="draft-retry">
						{retrying ? 'Trying…' : 'Try again now'}
					</button>
				</div>
			{/if}
		</div>
	{:else if showingDraft && draft}
		<div class="row">
			<p class="what">
				<strong id="draft-bar-heading" tabindex="-1" bind:this={heading}>Draft</strong>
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
				{#if draftStore.busy}<span class="busy" aria-live="polite">{draftStore.saving ? 'Saving…' : 'Applying changes…'}</span>{/if}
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
					disabled={Boolean(denied)}
					title={denied}
					data-testid="save-message"
				/>
				<button
					type="submit"
					class="btn primary"
					disabled={!valid || draftStore.saving || Boolean(denied)}
					title={denied ?? (valid ? undefined : 'A draft with errors cannot be saved')}
					data-testid="save"
				>
					Save as v{next}
				</button>
				<button
					type="button"
					class="btn quiet"
					onclick={() => (confirmDiscard = true)}
					disabled={draftStore.saving || Boolean(denied)}
					title={denied}
					data-testid="discard"
				>
					Discard
				</button>
			</form>
		</div>

		{#if denied}
			<p class="line" data-testid="draft-denied">Read-only: {denied}</p>
		{/if}
		{#if valid && draftUngrantable.length > 0}
			<div class="warn-line" role="status" data-testid="draft-ungrantable">
				<p>{ungrantableWarning('draft', draftUngrantable)}</p>
				<CapabilityList capabilities={draft.capabilities ?? draftUngrantable} ungrantable={draftUngrantable} label="Capabilities of the draft" testid="draft-capabilities" />
			</div>
		{/if}

		{#if draft.validation.error}
			<p class="line bad-line">{draft.validation.error}</p>
		{/if}
		{#if errors.length > 0 || warnings.length > 0}
			<DiagnosticList
				diagnostics={[...errors, ...warnings]}
				label="Problems of the draft"
				testid="draft-diagnostics"
				onpick={(diagnostic) => goToDiagnostic(design, ui, diagnostic)}
			/>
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
				<strong id="draft-bar-heading" tabindex="-1" bind:this={heading}>Version {shown.revision}</strong>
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
					disabled={shown.revision === deployed || integration.deploying !== undefined || Boolean(denied)}
					title={denied}
					onclick={() => (confirmDeploy = true)}
					data-testid="deploy-shown"
				>
					{integration.deploying === shown.revision ? 'Deploying…' : `Deploy v${shown.revision}`}
				</button>
			</div>
		</div>
		{#if shownUngrantable.length > 0}
			<p class="warn-line" role="status" data-testid="version-ungrantable">{ungrantableWarning(shown.revision, shownUngrantable)}</p>
		{/if}
		{#if savedAs === shown.revision}
			<p class="line" role="status" tabindex="-1" bind:this={savedStatus} data-testid="saved-status">
				Saved as version {savedAs}. It is not deployed yet.
			</p>
		{/if}
		{#if deployedNow === shown.revision && shown.revision === deployed}
			<p class="line" role="status" data-testid="deployed-status">Version {deployedNow} is deployed.</p>
		{/if}
	{:else}
		<div class="row"><p class="what"><strong id="draft-bar-heading" tabindex="-1" bind:this={heading}>Loading…</strong></p></div>
	{/if}

	{#if problem && problem.action !== 'load'}
		<div class="problem" role="alert" data-testid="draft-problem" data-kind={problem.kind}>
			<p>
				{#if problem.action === 'save' && problem.kind === 'stale'}
					<strong>Not saved: another version was saved since this draft was made from v{draft?.baseVersion}.</strong>
					<span>{describeProblem(problem)}</span>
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
				<DiagnosticList
					diagnostics={problem.diagnostics}
					label="Why it was refused"
					onpick={(diagnostic) => goToDiagnostic(design, ui, diagnostic)}
				/>
			{/if}
			<div class="problem-actions">
				{#if problem.action === 'save' && (problem.kind === 'stale' || problem.kind === 'unchanged')}
					<button type="button" class="btn" onclick={() => (confirmDiscard = true)} data-testid="problem-discard">Discard the draft</button>
				{/if}
				<button type="button" class="btn quiet small" onclick={() => draftStore.dismissProblem()}>Dismiss</button>
			</div>
		</div>
	{:else if problem?.action === 'load' && draftStore.loaded}
		<div class="problem" role="alert" data-testid="draft-problem" data-kind="load">
			<p><strong>The draft could not be read again: {describeProblem(problem)}</strong></p>
			<div class="problem-actions">
				<button type="button" class="btn" onclick={retry} disabled={retrying}>Try again now</button>
				<button type="button" class="btn quiet small" onclick={() => draftStore.dismissProblem()}>Dismiss</button>
			</div>
		</div>
	{/if}

	{#if deployProblem}
		<div class="problem" role="alert" data-testid="deploy-problem">
			<p><strong>The deploy did not work: {deployProblem.title}</strong>{#if deployProblem.detail}<span>{deployProblem.detail}</span>{/if}</p>
			{#if ungrantableOf(deployProblem)?.length}
				<div class="refused">
					<p>The sandbox cannot grant:</p>
					<CapabilityList capabilities={ungrantableOf(deployProblem) ?? []} ungrantable={ungrantableOf(deployProblem) ?? []} testid="deploy-ungrantable" />
				</div>
			{/if}
			{#if deployProblem.diagnostics?.length}
				<DiagnosticList diagnostics={deployProblem.diagnostics} label="Why the version was refused" testid="deploy-diagnostics" />
			{/if}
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
	{#if shownUngrantable.length > 0 && typeof shown.revision === 'number'}
		<p class="confirm-warn" data-testid="confirm-ungrantable"><strong>{ungrantableWarning(shown.revision, shownUngrantable)}</strong></p>
	{/if}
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

	.problem :global(.diagnostics) {
		flex-basis: 100%;
	}

	.problem-actions {
		display: flex;
		gap: 6px;
	}

	.warn-line {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 4px 8px;
		font-size: 0.85rem;
		overflow-wrap: anywhere;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.refused {
		flex-basis: 100%;
	}

	.confirm-warn {
		margin-bottom: 8px;
		padding: 4px 8px;
		color: var(--ink);
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
		overflow-wrap: anywhere;
	}
</style>
