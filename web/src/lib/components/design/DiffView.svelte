<script lang="ts">
	import { SvelteSet } from 'svelte/reactivity';
	import { ApiError } from '#lib/api/client.ts';
	import type { Diff, Problem, Revision } from '#lib/api/types.ts';
	import { foldDiff } from '#lib/design/diff.ts';
	import { getApi, getDesign } from '#lib/stores/context.ts';

	// A unified diff of the canonical texts of two revisions, with line
	// numbers, long runs of equal lines folded, and the structural changes
	// summarised above it.
	interface Props {
		from: Revision;
		to: Revision;
	}

	let { from, to }: Props = $props();

	const api = getApi();
	const design = getDesign();

	let diff = $state.raw<Diff>();
	let problem = $state.raw<Problem>();
	const open = new SvelteSet<string>();

	$effect(() => {
		let current = true;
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

	const rows = $derived(diff ? foldDiff(diff.lines, {}, open) : []);
	const changes = $derived(diff?.changes);
	const changedSteps = $derived(
		(changes?.steps ?? []).filter((step) => !changes?.flowsAdded.includes(step.flow) && !changes?.flowsRemoved.includes(step.flow))
	);
	const same = $derived(diff !== undefined && diff.added === 0 && diff.removed === 0);
</script>

<div class="view" data-testid="diff">
	{#if problem}
		<p class="error" role="alert">{problem.title}{problem.detail ? `: ${problem.detail}` : ''}</p>
	{:else if !diff}
		<p class="note">Comparing…</p>
	{:else}
		<p class="totals" data-testid="diff-totals">
			<span>+{diff.added} added</span>
			<span>−{diff.removed} removed</span>
		</p>
		{#if changes}
			<ul class="changes" data-testid="diff-changes">
				{#each changes.flowsAdded as flow (flow)}<li><span class="op">added</span> flow <code>{flow}</code></li>{/each}
				{#each changes.flowsRemoved as flow (flow)}<li><span class="op">removed</span> flow <code>{flow}</code></li>{/each}
				{#each changedSteps as step (step.flow + '/' + step.step)}
					<li>
						<span class="op">{step.change}</span> step <code>{step.flow} / {step.step}</code>
						{#if step.options?.length}: {step.options.join(', ')}{/if}
						{#if step.other} (and more than its options){/if}
					</li>
				{/each}
				{#each changes.flowsChanged.filter((flow) => !changedSteps.some((step) => step.flow === flow)) as flow (flow)}
					<li><span class="op">changed</span> flow <code>{flow}</code></li>
				{/each}
			</ul>
		{:else}
			<p class="note">One of the two does not parse: no structural summary.</p>
		{/if}
		{#if same}
			<p class="note">The two revisions have the same canonical text.</p>
		{/if}

		<table class="lines" data-testid="diff-lines">
			<caption class="sr-only">Lines of v{from === 'draft' ? 'the draft' : from} against {to === 'draft' ? 'the draft' : `v${to}`}</caption>
			<thead class="sr-only">
				<tr><th scope="col">Old line</th><th scope="col">New line</th><th scope="col">Change</th><th scope="col">Text</th></tr>
			</thead>
			<tbody>
				{#each rows as row, index (row.type === 'fold' ? row.key : index)}
					{#if row.type === 'fold'}
						<tr class="fold">
							<td colspan="4">
								<button type="button" class="btn quiet small" onclick={() => open.add(row.key)} data-testid="diff-fold">
									Show {row.lines.length} unchanged lines
								</button>
							</td>
						</tr>
					{:else}
						<tr class="line" data-op={row.line.op} data-testid="diff-line">
							<td class="n">{row.line.oldLine ?? ''}</td>
							<td class="n">{row.line.newLine ?? ''}</td>
							<td class="sign">{row.line.op === 'add' ? '+' : row.line.op === 'remove' ? '−' : ' '}<span class="sr-only">{row.line.op === 'add' ? 'added' : row.line.op === 'remove' ? 'removed' : ''}</span></td>
							<td class="text">{row.line.text}</td>
						</tr>
					{/if}
				{/each}
			</tbody>
		</table>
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

	.totals {
		display: flex;
		gap: 12px;
		font-size: 0.82rem;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}

	.changes {
		display: flex;
		flex-direction: column;
		gap: 2px;
		margin: 6px 0;
		font-size: 0.82rem;
	}

	.op {
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.04em;
		text-transform: uppercase;
	}

	.lines {
		width: 100%;
		margin-top: 6px;
		font-family: var(--mono);
		font-size: 0.74rem;
		line-height: 1.45;
		border-collapse: collapse;
		background: var(--well);
		border: 1px solid var(--line);
	}

	.n {
		width: 2.4rem;
		padding: 0 4px;
		color: var(--ink-2);
		text-align: right;
		user-select: none;
		vertical-align: top;
	}

	.sign {
		width: 1rem;
		text-align: center;
		vertical-align: top;
		font-weight: 700;
	}

	.text {
		padding-right: 6px;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}

	/* A sign in its own column and a wash: never colour alone. */
	.line[data-op='add'] {
		background: color-mix(in srgb, var(--ok) 14%, transparent);
	}

	.line[data-op='remove'] {
		background: color-mix(in srgb, var(--bad) 14%, transparent);
	}

	.fold td {
		padding: 2px 6px;
		border-top: 1px dashed var(--line);
		border-bottom: 1px dashed var(--line);
	}
</style>
