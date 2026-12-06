<script lang="ts">
	import type { Capability } from '#lib/api/types.ts';
	import { markUngrantable } from '#lib/capabilities.ts';

	// Capabilities as DIF reports them: a kind, a target, and where in the
	// document. Those the sandbox cannot grant are marked with a word, never
	// with colour alone. Targets are text from a document: never markup.
	interface Props {
		capabilities: readonly Capability[];
		ungrantable?: readonly Capability[];
		/** Names the list for a screen reader. */
		label?: string;
		testid?: string;
		/** Without the flow and step: a grant holds for the whole runtime. */
		bare?: boolean;
	}

	let { capabilities, ungrantable = [], label, testid = 'capabilities', bare = false }: Props = $props();

	const listed = $derived(markUngrantable(capabilities, ungrantable));
</script>

<ul class="capabilities" aria-label={label} data-testid={testid}>
	{#each listed as { capability, ungrantable: refused }, index (index)}
		<li data-testid="capability" data-ungrantable={refused ? '' : undefined}>
			{#if refused}<span class="word" data-testid="ungrantable-mark">ungrantable</span>{/if}
			<code>{capability.kind}</code>
			<span class="target">{capability.target}</span>
			{#if !bare && capability.flow}<span class="where">{capability.step ? `${capability.flow} / ${capability.step}` : capability.flow}</span>{/if}
		</li>
	{/each}
</ul>

<style>
	.capabilities {
		display: flex;
		flex-direction: column;
		gap: 3px;
		margin: 0;
		padding: 0;
		list-style: none;
		font-size: 0.82rem;
	}

	li {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 2px 6px;
	}

	.target {
		font-family: var(--mono);
		font-size: 0.8rem;
		overflow-wrap: anywhere;
	}

	.where {
		color: var(--ink-2);
	}

	/* A word, framed: never colour alone. */
	.word {
		padding: 0 5px;
		font-size: 0.66rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--bad);
		border-radius: 3px;
	}
</style>
