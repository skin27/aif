<script lang="ts">
	import type { Diagnostic } from '#lib/api/types.ts';
	import { placeOf } from './focus.ts';

	// Diagnostics as a list: severity, message, place. Each is a button when
	// `onpick` is given (it moves to where the diagnostic points).
	interface Props {
		diagnostics: readonly Diagnostic[];
		label: string;
		onpick?: (diagnostic: Diagnostic) => void;
		testid?: string;
	}

	let { diagnostics, label, onpick, testid }: Props = $props();
</script>

<ul class="diagnostics" aria-label={label} data-testid={testid}>
	{#each diagnostics as diagnostic, index (index)}
		<li>
			{#if onpick}
				<button type="button" class="diagnostic" data-severity={diagnostic.severity} onclick={() => onpick(diagnostic)}>
					<span class="severity">{diagnostic.severity}</span>
					<span class="message">{diagnostic.message}</span>
					<span class="place">{placeOf(diagnostic)}</span>
				</button>
			{:else}
				<span class="diagnostic" data-severity={diagnostic.severity}>
					<span class="severity">{diagnostic.severity}</span>
					<span class="message">{diagnostic.message}</span>
					<span class="place">{placeOf(diagnostic)}</span>
				</span>
			{/if}
		</li>
	{/each}
</ul>

<style>
	.diagnostics {
		display: flex;
		flex-direction: column;
		gap: 2px;
		max-height: 7.5rem;
		overflow-y: auto;
	}

	.diagnostic {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 2px 10px;
		width: 100%;
		padding: 3px 6px;
		font-size: 0.84rem;
		text-align: left;
		background: transparent;
		border: 1px solid transparent;
		border-radius: 4px;
	}

	button.diagnostic {
		cursor: pointer;
	}

	button.diagnostic:hover {
		border-color: var(--line-strong);
		background: var(--raised);
	}

	.severity {
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
	}

	.diagnostic[data-severity='error'] .severity::before {
		content: '■ ';
		color: var(--bad);
	}

	.diagnostic[data-severity='warning'] .severity::before {
		content: '▲ ';
		color: var(--warn);
	}

	.message {
		overflow-wrap: anywhere;
	}

	.place {
		font-family: var(--mono);
		font-size: 0.76rem;
		color: var(--ink-2);
	}
</style>
