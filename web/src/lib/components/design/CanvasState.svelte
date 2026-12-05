<script lang="ts">
	import { getDesign } from '#lib/stores/context.ts';

	// What the canvas area says while there is no graph to draw.
	const design = getDesign();

	const revision = $derived(design.shown.revision);
	const problem = $derived(
		typeof revision === 'number' ? design.integration.versionProblem(revision) : design.integration.problem
	);
</script>

<div class="state" role="status" data-testid="canvas-state">
	{#if problem}
		<p><strong>The graph cannot be shown: {problem.title}</strong></p>
		{#if problem.detail}<p>{problem.detail}</p>{/if}
	{:else if design.integration.loaded && revision === undefined}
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
		padding-top: 18vh;
		color: var(--ink-2);
		text-align: center;
	}
</style>
