<script lang="ts">
	// The place of the assistant: layout only in this slice. There is no
	// conversation here and none is pretended.
	interface Props {
		open: boolean;
	}

	let { open = $bindable() }: Props = $props();
</script>

<aside class="dock" class:open aria-label="Assistant" data-testid="dock">
	<button
		type="button"
		class="toggle"
		aria-expanded={open}
		aria-controls="assistant-panel"
		onclick={() => (open = !open)}
	>
		<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
			<path
				d="M2.5 3.5h11a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1H8l-3.5 2.6V11.5h-2a1 1 0 0 1-1-1v-6a1 1 0 0 1 1-1z"
				fill="none"
				stroke="currentColor"
				stroke-width="1.6"
				stroke-linejoin="round"
			/>
		</svg>
		<span class="label">Assistant</span>
		<svg class="chevron" viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
			<path d="m6 3.5 4.5 4.5L6 12.5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
		</svg>
	</button>

	<div id="assistant-panel" class="panel" hidden={!open}>
		<p class="note">The assistant arrives in a later slice.</p>

		<form class="compose" onsubmit={(event) => event.preventDefault()}>
			<label class="sr-only" for="assistant-input">Message the assistant</label>
			<input id="assistant-input" type="text" placeholder="Not available yet" disabled />
			<button type="submit" disabled>Send</button>
		</form>
	</div>
</aside>

<style>
	.dock {
		display: flex;
		flex-direction: column;
		width: 2.75rem;
		min-height: 0;
		background: var(--surface);
		border-left: 1px solid var(--line);
	}

	.dock.open {
		width: min(20rem, 86vw);
	}

	/* Narrow: the open dock lies over the grid instead of squeezing it. */
	@media (max-width: 48rem) {
		.dock.open {
			position: absolute;
			top: 0;
			right: 0;
			bottom: 0;
			z-index: 1;
			box-shadow: -12px 0 24px rgb(0 0 0 / 0.35);
		}
	}

	.toggle {
		display: flex;
		flex: none;
		align-items: center;
		gap: 8px;
		width: 100%;
		height: 2.75rem;
		padding: 0 13px;
		font-size: 0.9rem;
		font-weight: 650;
		text-align: left;
		background: none;
		border: 0;
		border-bottom: 1px solid var(--line);
		cursor: pointer;
	}

	.toggle:hover {
		background: var(--raised);
	}

	.toggle:focus-visible {
		outline-offset: -3px;
	}

	.label {
		flex: 1;
	}

	.chevron {
		color: var(--ink-2);
	}

	/* Collapsed: a rail with the icon; the name stays for screen readers. */
	.dock:not(.open) .label,
	.dock:not(.open) .chevron {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
	}

	.panel {
		display: flex;
		flex: 1;
		flex-direction: column;
		justify-content: space-between;
		gap: 12px;
		min-height: 0;
		padding: 14px 13px 13px;
	}

	.panel[hidden] {
		display: none;
	}

	.note {
		font-size: 0.9rem;
		color: var(--ink-2);
	}

	.compose {
		display: flex;
		gap: 6px;
	}

	input {
		flex: 1;
		min-width: 0;
		height: 2.1rem;
		padding: 0 9px;
		font-size: 0.88rem;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	input::placeholder {
		color: var(--ink-2);
		opacity: 1;
	}

	.compose button {
		height: 2.1rem;
		padding: 0 12px;
		font-size: 0.88rem;
		font-weight: 600;
		color: var(--ink-2);
		background: var(--raised);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	input:disabled,
	.compose button:disabled {
		cursor: not-allowed;
	}
</style>
