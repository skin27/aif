<script lang="ts">
	import { untrack } from 'svelte';
	import { parseMarkdown, type Block, type Inline } from '#lib/assistant/markdown.ts';

	// The assistant's Markdown, as elements and text nodes made here: the text
	// is never read as HTML (see markdown.ts for the subset). While a message
	// streams, it is parsed at most once an animation frame, however many
	// pieces arrive in it.
	interface Props {
		source: string;
		/** The text still grows. */
		live?: boolean;
	}

	let { source, live = false }: Props = $props();

	let blocks = $state.raw<Block[]>(untrack(() => parseMarkdown(source)));
	let parsed = untrack(() => source);
	let frame = 0;

	$effect(() => {
		const next = source;
		if (next === parsed) return;
		if (!live) {
			cancelAnimationFrame(frame);
			frame = 0;
			parsed = next;
			blocks = parseMarkdown(next);
			return;
		}
		if (frame) return;
		frame = requestAnimationFrame(() => {
			frame = 0;
			// The text as it is by now: pieces that came meanwhile are in it.
			const latest = untrack(() => source);
			parsed = latest;
			blocks = parseMarkdown(latest);
		});
	});

	$effect(() => () => cancelAnimationFrame(frame));
</script>

{#snippet inline(nodes: Inline[])}
	{#each nodes as node, index (index)}
		{#if node.type === 'text'}{node.text}{:else if node.type === 'code'}<code>{node.text}</code>{:else if node.type === 'em'}<em>{@render inline(node.children)}</em>{:else if node.type === 'strong'}<strong>{@render inline(node.children)}</strong>{:else if node.external}<a href={node.href} target="_blank" rel="noopener noreferrer">{@render inline(node.children)}</a>{:else}<a href={node.href}>{@render inline(node.children)}</a>{/if}
	{/each}
{/snippet}

<div class="markdown" data-testid="markdown">
	{#each blocks as block, index (index)}
		{#if block.type === 'paragraph'}
			<p>{@render inline(block.children)}</p>
		{:else if block.type === 'heading'}
			<p class="heading"><strong>{@render inline(block.children)}</strong></p>
		{:else if block.type === 'plain'}
			<p class="plain" data-testid="markdown-plain">{block.text}</p>
		{:else if block.type === 'code'}
			<pre class="code" data-info={block.info || undefined}><code>{block.text}</code></pre>
		{:else if block.ordered}
			<ol start={block.start}>
				{#each block.items as item, itemIndex (itemIndex)}<li>{@render inline(item)}</li>{/each}
			</ol>
		{:else}
			<ul>
				{#each block.items as item, itemIndex (itemIndex)}<li>{@render inline(item)}</li>{/each}
			</ul>
		{/if}
	{/each}
</div>

<style>
	.markdown {
		display: flex;
		flex-direction: column;
		gap: 6px;
		overflow-wrap: anywhere;
	}

	p,
	li {
		white-space: pre-line;
	}

	.plain {
		white-space: pre-wrap;
	}

	ul,
	ol {
		margin: 0;
		padding-left: 1.3rem;
	}

	ul {
		list-style: disc;
	}

	.code {
		margin: 0;
		padding: 6px 8px;
		overflow-x: auto;
		font-size: 0.8rem;
		line-height: 1.4;
		white-space: pre;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	code {
		overflow-wrap: anywhere;
	}

	p > code,
	li > code,
	em > code,
	strong > code,
	a > code {
		padding: 0 3px;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: 3px;
	}

	a {
		color: var(--focus);
	}
</style>
