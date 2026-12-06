<script lang="ts">
	import type { Snippet } from 'svelte';

	// A question before something that cannot be taken back: a modal dialog of
	// the browser, so the focus stays in it and Escape cancels.
	interface Props {
		open: boolean;
		title: string;
		confirm: string;
		onconfirm: () => void;
		children: Snippet;
		testid?: string;
	}

	let { open = $bindable(), title, confirm, onconfirm, children, testid }: Props = $props();

	let dialog: HTMLDialogElement | undefined = $state();

	$effect(() => {
		if (!dialog) return;
		if (open && !dialog.open) dialog.showModal();
		else if (!open && dialog.open) dialog.close();
	});

	function yes() {
		open = false;
		onconfirm();
	}
</script>

<dialog bind:this={dialog} onclose={() => (open = false)} aria-labelledby="{testid}-title" data-testid={testid}>
	<h2 id="{testid}-title">{title}</h2>
	<div class="body">{@render children()}</div>
	<div class="actions">
		<button type="button" class="btn quiet" onclick={() => (open = false)}>Cancel</button>
		<button type="button" class="btn primary" onclick={yes} data-testid="confirm">{confirm}</button>
	</div>
</dialog>

<style>
	dialog {
		max-width: 30rem;
		padding: 18px 20px;
		color: var(--ink);
		background: var(--surface);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius);
	}

	dialog::backdrop {
		background: rgb(0 0 0 / 0.45);
	}

	h2 {
		margin-bottom: 8px;
		font-size: 1.05rem;
	}

	.body {
		color: var(--ink-2);
		font-size: 0.92rem;
	}

	.actions {
		display: flex;
		justify-content: flex-end;
		gap: 8px;
		margin-top: 16px;
	}
</style>
