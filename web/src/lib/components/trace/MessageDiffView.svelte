<script lang="ts">
	import type { TraceMessage } from '#lib/api/types.ts';
	import { foldDiff } from '#lib/design/diff.ts';
	import { messageDiff } from '#lib/trace/message.ts';

	// How a step's output differs from its input: the headers added, removed
	// and changed, then the body line by line, long runs of equal lines
	// folded. Text only, as the message views are.
	interface Props {
		before: TraceMessage;
		after: TraceMessage;
	}

	let { before, after }: Props = $props();

	const diff = $derived(messageDiff(before, after));
	const rows = $derived(diff.body ? foldDiff(diff.body) : []);
	const CHANGE_WORD = { added: 'added', removed: 'removed', changed: 'changed' } as const;
</script>

<div class="diff" data-testid="message-diff">
	{#if diff.same}
		<p class="quiet" data-testid="diff-same">The output is the same as the input.</p>
	{/if}
	<section aria-label="Headers that differ">
		<h5>Headers</h5>
		{#if diff.headers.length === 0}
			<p class="quiet" data-testid="diff-headers-same">No header differs.</p>
		{:else}
			<ul class="changes" data-testid="diff-headers">
				{#each diff.headers as change (change.name)}
					<li data-testid="diff-header" data-change={change.change}>
						<span class="word">{CHANGE_WORD[change.change]}</span>
						<code>{change.name}</code>
						{#if change.change === 'changed'}
							<code class="old">{change.before}</code><span aria-hidden="true">→</span><span class="sr-only">to</span><code>{change.after}</code>
						{:else if change.change === 'added'}
							<code>{change.after}</code>
						{:else}
							<code class="old">{change.before}</code>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
	</section>
	<section aria-label="Body, line by line">
		<h5>Body</h5>
		{#if diff.bodyNote}<p class="quiet" data-testid="diff-body-note">{diff.bodyNote}</p>{/if}
		{#if diff.body}
			{#if diff.body.every((line) => line.op === 'equal')}
				<p class="quiet" data-testid="diff-body-same">The body is the same.</p>
			{:else}
				<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
				<pre class="lines" tabindex="0" data-testid="diff-body">{#each rows as row, index (index)}{#if row.type === 'fold'}<span class="fold">… {row.lines.length} equal lines …</span>
{:else}<span class="line" data-op={row.line.op}><span class="sign" aria-hidden="true">{row.line.op === 'add' ? '+' : row.line.op === 'remove' ? '−' : ' '}</span><span class="sr-only">{row.line.op === 'add' ? 'added: ' : row.line.op === 'remove' ? 'removed: ' : ''}</span>{row.line.text}</span>
{/if}{/each}</pre>
			{/if}
		{/if}
	</section>
</div>

<style>
	.diff {
		display: flex;
		flex-direction: column;
		gap: 8px;
		font-size: 0.84rem;
	}

	h5 {
		margin: 0 0 3px;
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.quiet {
		font-size: 0.8rem;
		color: var(--ink-2);
	}

	.changes {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.changes li {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 2px 6px;
		overflow-wrap: anywhere;
	}

	.old {
		text-decoration: line-through;
		color: var(--ink-2);
	}

	.word {
		padding: 0 4px;
		font-size: 0.66rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--ink-2);
		border-radius: 3px;
	}

	.lines {
		max-height: 22rem;
		margin: 0;
		padding: 6px 0;
		overflow: auto;
		font-family: var(--mono);
		font-size: 0.78rem;
		line-height: 1.45;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.line {
		display: block;
		padding: 0 8px;
	}

	.line[data-op='add'] {
		background: var(--series-fill);
		box-shadow: inset 3px 0 0 var(--series);
	}

	.line[data-op='remove'] {
		background: var(--bad-wash);
		box-shadow: inset 3px 0 0 var(--bad);
	}

	.sign {
		display: inline-block;
		width: 1.2em;
		font-weight: 700;
	}

	.fold {
		display: block;
		padding: 0 8px;
		font-style: italic;
		color: var(--ink-2);
	}
</style>
