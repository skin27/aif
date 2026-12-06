<script lang="ts">
	import { describeProblem } from '#lib/problem.ts';
	import { getDesign } from '#lib/stores/context.ts';

	// What the canvas area says while there is no graph to draw: loading, or
	// why not, with a way to try again. Failed reads are also tried again by
	// themselves.
	const design = getDesign();

	const revision = $derived(design.shown.revision);
	const draftProblem = $derived(!design.draft.loaded && design.draft.problem?.action === 'load' ? design.draft.problem : undefined);
	const problem = $derived(
		draftProblem ??
			(typeof revision === 'number' ? design.integration.versionProblem(revision) : undefined) ??
			design.integration.versionsProblem ??
			design.integration.problem
	);
	let retrying = $state(false);

	async function retry() {
		retrying = true;
		await Promise.all([design.draft.loaded ? Promise.resolve() : design.draft.retry(), design.integration.retry()]);
		retrying = false;
	}
</script>

<div class="state" role="status" data-testid="canvas-state">
	{#if problem}
		<p>
			<strong>
				{draftProblem ? 'Whether there is a draft cannot be read' : 'The graph cannot be shown'}: {describeProblem(problem)}
			</strong>
		</p>
		<p>It is tried again by itself.</p>
		<p>
			<button type="button" class="btn" onclick={retry} disabled={retrying} data-testid="canvas-retry">
				{retrying ? 'Trying…' : 'Try again now'}
			</button>
		</p>
	{:else if design.integration.loaded && design.draft.loaded && revision === undefined}
		<p>This integration has no version yet.</p>
	{:else}
		<p>Loading the graph…</p>
	{/if}
</div>

<style>
	.state {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 6px;
		padding: 18vh 16px 0;
		color: var(--ink-2);
		text-align: center;
	}

	.state strong {
		color: var(--ink);
	}
</style>
