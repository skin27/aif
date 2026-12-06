<script lang="ts">
	import type { Problem, Target } from '#lib/api/types.ts';
	import { formatClock } from '#lib/format.ts';
	import { noteAuthorText } from '#lib/roles.ts';
	import { getDesign, getSession } from '#lib/stores/context.ts';
	import { targetKey } from '#lib/stores/notes.svelte.ts';
	import Confirm from './Confirm.svelte';

	// Notes: the note of the selected target, as plain text (no Markdown is
	// rendered in this slice), editable, deletable, with who wrote it.
	const design = getDesign();
	const notes = $derived(design.notes);
	const session = getSession();
	/** Why the roles of the page do not allow writing notes. */
	const denied = $derived(session.why('operator', 'Writing notes'));

	const target = $derived.by((): Target => {
		const subject = design.subject;
		if (subject.kind === 'step') return { flow: subject.flow, step: subject.step };
		if (subject.kind === 'flow') return { flow: subject.flow };
		return {};
	});
	const key = $derived(targetKey(target));
	const note = $derived(notes.of(target));
	const what = $derived(
		design.subject.kind === 'step' ? 'this step' : design.subject.kind === 'flow' ? 'this flow' : 'this integration'
	);

	let editing = $state(false);
	let text = $state('');
	let problem = $state.raw<Problem>();
	let confirmDelete = $state(false);

	// Another target: leave the editor.
	$effect(() => {
		void key;
		editing = false;
		problem = undefined;
	});

	function edit() {
		text = note?.markdown ?? '';
		editing = true;
	}

	async function save() {
		if (!text.trim()) return;
		problem = await notes.put(target, text);
		if (!problem) editing = false;
	}

	async function remove() {
		problem = await notes.delete(target);
	}
</script>

<div class="notes" data-testid="notes">
	{#if !notes.loaded && !notes.problem}
		<p class="hint">Loading…</p>
	{:else if notes.problem}
		<p class="error" role="alert">The notes cannot be read: {notes.problem.title}</p>
	{:else if editing}
		<form
			onsubmit={(event) => {
				event.preventDefault();
				void save();
			}}
		>
			<label for="note-text">Note on {what}</label>
			<textarea id="note-text" class="input" rows="8" maxlength="65536" bind:value={text} data-testid="note-text"></textarea>
			<p class="hint">Plain text; Markdown is kept as written and shown as text.</p>
			<div class="actions">
				<button type="submit" class="btn primary" disabled={!text.trim() || notes.saving === key} data-testid="note-save">Save note</button>
				<button type="button" class="btn quiet" onclick={() => (editing = false)}>Cancel</button>
			</div>
		</form>
	{:else if note}
		<p class="meta" data-testid="note-author" data-author={note.author}>
			{noteAuthorText(note)} · {new Date(note.updatedAt).toISOString().slice(0, 10)} {formatClock(new Date(note.updatedAt))}
		</p>
		<div class="text" data-testid="note-body">{note.markdown}</div>
		{#if denied}
			<p class="hint" data-testid="note-denied">{denied}</p>
		{:else}
			<div class="actions">
				<button type="button" class="btn" onclick={edit} data-testid="note-edit">Edit</button>
				<button type="button" class="btn quiet" onclick={() => (confirmDelete = true)} disabled={notes.saving === key} data-testid="note-delete">Delete</button>
			</div>
		{/if}
	{:else}
		<p class="hint">No note on {what}.</p>
		{#if denied}
			<p class="hint" data-testid="note-denied">{denied}</p>
		{:else}
			<div class="actions">
				<button type="button" class="btn" onclick={edit} data-testid="note-add">Add a note</button>
			</div>
		{/if}
	{/if}
	{#if problem}
		<p class="error" role="alert">{problem.title}{problem.detail ? `: ${problem.detail}` : ''}</p>
	{/if}
</div>

<Confirm bind:open={confirmDelete} title="Delete the note?" confirm="Delete" onconfirm={remove} testid="confirm-delete-note">
	<p>The note on {what} is deleted for everyone.</p>
</Confirm>

<style>
	.notes,
	form {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	label {
		font-size: 0.86rem;
		font-weight: 600;
	}

	textarea {
		font-family: var(--font) !important;
	}

	.hint,
	.meta {
		font-size: 0.8rem;
		color: var(--ink-2);
	}

	/* Shown as text: white space as written, no markup. */
	.text {
		padding: 8px 10px;
		font-size: 0.9rem;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.actions {
		display: flex;
		gap: 6px;
	}

	.error {
		padding: 4px 8px;
		font-size: 0.82rem;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}
</style>
