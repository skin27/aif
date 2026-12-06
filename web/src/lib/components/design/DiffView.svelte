<script lang="ts">
	import { ApiError } from '#lib/api/client.ts';
	import type { Diff, Problem, Revision } from '#lib/api/types.ts';
	import { describeProblem } from '#lib/problem.ts';
	import { getApi, getDesign } from '#lib/stores/context.ts';
	import DiffLines from './DiffLines.svelte';

	// The diff of two revisions of the open integration, asked of the Factory
	// and shown by DiffLines.
	interface Props {
		from: Revision;
		to: Revision;
	}

	let { from, to }: Props = $props();

	const api = getApi();
	const design = getDesign();

	let diff = $state.raw<Diff>();
	let problem = $state.raw<Problem>();
	/** Raised to ask again, after a failure. */
	let attempt = $state(0);

	$effect(() => {
		void attempt;
		let current = true;
		problem = undefined;
		api.diff(design.integration.id, { from, to }).then(
			(answer) => {
				if (current) diff = answer;
			},
			(error: unknown) => {
				if (current) problem = error instanceof ApiError ? error.problem : { title: 'The diff failed', status: 0, detail: String(error) };
			}
		);
		return () => {
			current = false;
		};
	});
</script>

<div class="view" data-testid="diff">
	{#if problem}
		<div class="error" role="alert" data-testid="diff-problem">
			<p>The difference cannot be shown: {describeProblem(problem)}</p>
			<button type="button" class="btn small" onclick={() => (attempt += 1)} data-testid="diff-retry">Try again</button>
		</div>
	{:else if !diff}
		<p class="note">Comparing…</p>
	{:else}
		<DiffLines {diff} />
	{/if}
</div>

<style>
	.note {
		font-size: 0.85rem;
		color: var(--ink-2);
	}

	.error {
		padding: 4px 8px;
		font-size: 0.82rem;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}
</style>
