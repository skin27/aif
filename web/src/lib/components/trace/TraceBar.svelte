<script lang="ts">
	import { getDesign } from '#lib/stores/context.ts';

	// Above the canvas in Trace mode: that it is read-only, and which version
	// the canvas shows (the one the selected execution ran, when it is known).
	const design = getDesign();

	const shown = $derived(design.shown.revision);
	const ran = $derived(design.trace?.selectedSummary?.version);
	const deployed = $derived(design.integration.deployed);
	const asked = $derived(design.view.rev !== undefined);
	const why = $derived(
		asked ? 'as asked' : ran !== undefined && shown === ran ? 'the version the execution ran' : shown === deployed ? 'the deployed version' : ''
	);
</script>

<div class="bar" role="region" aria-label="Trace mode" data-testid="trace-bar">
	<p>
		<span class="tag">Trace mode</span>
		<strong>Read-only.</strong>
		{#if typeof shown === 'number'}
			<span data-testid="trace-bar-version">Showing v{shown}{why ? `, ${why}` : ''}.</span>
		{/if}
		<span class="quiet">Choose an execution to light its path; open a step to see its messages.</span>
	</p>
	<a class="btn quiet small" href={design.href({ mode: undefined, rev: undefined })} data-testid="trace-bar-design">Back to Design</a>
</div>

<style>
	.bar {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: 6px 14px;
		padding: 7px 16px;
		font-size: 0.86rem;
		background: var(--surface);
		border-bottom: 1px solid var(--line);
	}

	.tag {
		margin-right: 4px;
		padding: 1px 6px;
		font-size: 0.7rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--ink);
		border-radius: 3px;
	}

	.quiet {
		color: var(--ink-2);
	}
</style>
