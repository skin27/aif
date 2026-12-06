<script lang="ts">
	import type { TraceMessage } from '#lib/api/types.ts';
	import { bodyView, cutSentence, headerRows, messageNotes } from '#lib/trace/message.ts';

	// A message as it was at a state: what is not whole about it in words
	// (masked, incomplete, truncated), its body, then its headers. All of it
	// is the runtime's data and is shown as text, never as HTML: a body that
	// holds markup reads as the markup.
	interface Props {
		message: TraceMessage;
		testid?: string;
		/** Smaller, for the dock. */
		compact?: boolean;
	}

	let { message, testid = 'trace-message', compact = false }: Props = $props();

	const notes = $derived(messageNotes(message));
	const body = $derived(bodyView(message));
	const headers = $derived(headerRows(message));
</script>

<div class="message" class:compact data-testid={testid}>
	{#if notes.length > 0}
		<ul class="notes" data-testid="message-notes">
			{#each notes as note (note)}
				<li>{note}</li>
			{/each}
		</ul>
	{/if}

	<section class="part" aria-label="Body">
		<h5>Body <span class="kind" data-testid="body-kind" data-kind={body.kind}>{body.label}</span></h5>
		{#if body.kind === 'none'}
			<p class="quiet" data-testid="body-none">The message has no body.</p>
		{:else if body.kind === 'incomplete'}
			<p class="quiet" data-testid="body-incomplete">Incomplete: the history did not store the body (too large, or of a type it cannot keep).</p>
		{:else}
			{#if body.cut}<p class="cut" data-testid="body-cut">Truncated. {cutSentence(body.cut)}</p>{/if}
			<!-- Scrolls when long: it can take the focus, so that the keyboard scrolls it. -->
			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<pre class="text" tabindex="0" aria-label="Body, {body.label}" data-testid="body-text">{body.text}</pre>
		{/if}
	</section>

	<section class="part" aria-label="Headers">
		<h5>Headers <span class="kind">{headers.length}</span></h5>
		{#if headers.length === 0}
			<p class="quiet">No headers.</p>
		{:else}
			<table class="headers" data-testid="headers">
				<tbody>
					{#each headers as row (row.name)}
						<tr data-testid="header" data-name={row.name} data-masked={row.masked ? '' : undefined} data-incomplete={row.incomplete ? '' : undefined}>
							<th scope="row"><code>{row.name}</code></th>
							<td>
								{#if row.incomplete}
									<span class="word" data-testid="header-incomplete">incomplete</span>
									<span class="quiet">the history did not store it</span>
								{:else}
									{#if row.masked}<span class="word" data-testid="header-masked">masked</span>{/if}
									<code class="value">{row.value}</code>
									{#if row.type !== 'text'}<span class="quiet">({row.type})</span>{/if}
									{#if row.cut}<span class="word" data-testid="header-cut">truncated</span> <span class="quiet">{cutSentence(row.cut)}</span>{/if}
								{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
	</section>
</div>

<style>
	.message {
		display: flex;
		flex-direction: column;
		gap: 8px;
		min-width: 0;
		font-size: 0.84rem;
	}

	.notes {
		display: flex;
		flex-direction: column;
		gap: 3px;
	}

	.notes li {
		padding: 3px 7px;
		font-size: 0.8rem;
		overflow-wrap: anywhere;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	h5 {
		margin: 0 0 3px;
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.kind {
		margin-left: 4px;
		font-weight: 600;
		letter-spacing: 0;
		text-transform: none;
	}

	.text {
		max-height: 18rem;
		margin: 0;
		padding: 6px 8px;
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

	.compact .text {
		max-height: 10rem;
	}

	.cut {
		margin-bottom: 3px;
		padding: 2px 6px;
		font-size: 0.78rem;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.quiet {
		font-size: 0.8rem;
		color: var(--ink-2);
	}

	.headers {
		width: 100%;
		border-collapse: collapse;
	}

	.headers th,
	.headers td {
		padding: 2px 6px 2px 0;
		vertical-align: baseline;
		text-align: left;
		border-bottom: 1px solid var(--line);
	}

	.headers th {
		width: 1%;
		font-weight: 400;
		white-space: nowrap;
	}

	.value {
		overflow-wrap: anywhere;
	}

	/* A word, framed: never colour alone. */
	.word {
		padding: 0 4px;
		font-size: 0.66rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--ink-2);
		border-radius: 3px;
	}
</style>
