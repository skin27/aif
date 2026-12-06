<script lang="ts">
	import type { Diagnostic } from '#lib/api/types.ts';
	import { describeProblem } from '#lib/problem.ts';
	import { getDesign, getUi } from '#lib/stores/context.ts';
	import { placeOf } from './focus.ts';

	// The source of the draft, or of the version shown, as text. Applying it
	// replaces the draft's source; the validation's diagnostics are listed
	// with their line and column, and a click puts the cursor there. Text that
	// is not applied is kept by the design state of the integration, so that
	// it survives a change of selection or tab; it belongs to the revision it
	// was taken from, and is never shown under the name of another.
	const design = getDesign();
	const ui = getUi();

	const source = $derived(design.source);
	const revision = $derived(design.shown.revision);
	const showingDraft = $derived(revision === 'draft');
	const diagnostics = $derived(showingDraft ? (design.draft.draft?.validation.diagnostics ?? []) : []);
	const validationError = $derived(showingDraft ? design.draft.draft?.validation.error : undefined);

	const buffer = $derived(design.sourceEdit);
	/** The kept text belongs to the revision shown. */
	const own = $derived(buffer !== undefined && revision !== undefined && buffer.revision === revision);
	/** Unapplied text of another revision: kept, and this one is read-only until it is dealt with. */
	const elsewhere = $derived(buffer !== undefined && !own && buffer.text !== buffer.base);
	// The draft can always be fixed as text, also when it does not parse.
	const editable = $derived((showingDraft || design.shown.editable) && !elsewhere && !design.denied);
	const text = $derived(own && buffer ? buffer.text : (source ?? ''));
	const dirty = $derived(own && buffer !== undefined && buffer.text !== buffer.base);
	/** The source changed under an edit in progress (a form edit, a save elsewhere). */
	const moved = $derived(dirty && buffer !== undefined && source !== undefined && source !== buffer.base);
	const lines = $derived(Math.max(1, text.split('\n').length));

	let applying = $state(false);
	let problem = $state<string>();
	let area: HTMLTextAreaElement | undefined = $state();
	let gutter: HTMLElement | undefined = $state();

	function label(of: 'draft' | number): string {
		return of === 'draft' ? 'the draft' : `version ${of}`;
	}

	function typed(event: Event & { currentTarget: HTMLTextAreaElement }) {
		if (revision === undefined || source === undefined) return;
		const base = own && buffer ? buffer.base : source;
		const value = event.currentTarget.value;
		if (value === base) design.discardSourceEdit();
		else design.editSource(revision, base, value);
	}

	/** Shows the revision the kept text belongs to. */
	function showKept() {
		if (!buffer) return;
		if (buffer.revision === 'draft') design.go({ rev: undefined });
		else design.go({ rev: String(buffer.revision) });
	}

	function offsetOf(value: string, line: number, col: number): number {
		const rows = value.split('\n');
		let offset = 0;
		for (let i = 0; i < Math.min(line - 1, rows.length); i++) offset += rows[i]!.length + 1;
		const row = rows[Math.min(line, rows.length) - 1] ?? '';
		return offset + Math.min(Math.max(col - 1, 0), row.length);
	}

	function place(line: number, col: number, length = 0) {
		if (!area) return;
		const start = offsetOf(text, line, col);
		area.focus();
		area.setSelectionRange(start, start + length);
		// Bring the line into view: a line is about one line-height tall.
		const lineHeight = parseFloat(getComputedStyle(area).lineHeight) || 18;
		area.scrollTop = Math.max(0, (line - 4) * lineHeight);
		sync();
	}

	function jump(diagnostic: Diagnostic) {
		if (diagnostic.line) place(diagnostic.line, diagnostic.col ?? 1, diagnostic.length ?? 0);
	}

	// A diagnostic elsewhere asked for a place in the source.
	$effect(() => {
		const focus = ui.focus;
		if (!area || focus?.line === undefined || focus.step !== undefined) return;
		ui.focus = undefined;
		place(focus.line, focus.col ?? 1);
	});

	function sync() {
		if (gutter && area) gutter.scrollTop = area.scrollTop;
	}

	async function apply() {
		if (!dirty || applying || !buffer) return;
		applying = true;
		problem = undefined;
		const sent = buffer.text;
		const applied = await design.putSource(sent);
		applying = false;
		if (applied) {
			// Applied: the editor follows the draft's source again, unless it was typed in meanwhile.
			if (design.sourceEdit?.text === sent) design.discardSourceEdit();
		} else {
			const refusal = design.draft.problem;
			problem = refusal ? describeProblem(refusal) : 'The source was not applied.';
		}
	}

	function revert() {
		design.discardSourceEdit();
		problem = undefined;
	}

	function keydown(event: KeyboardEvent) {
		if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
			event.preventDefault();
			void apply();
		}
	}
</script>

<div class="source" data-testid="source-editor">
	{#if elsewhere && buffer}
		<p class="warn" role="status" data-testid="source-kept">
			Changes to the source of {label(buffer.revision)} that are not applied are kept.
			{#if buffer.revision !== 'draft' || design.draft.draft}
				<button type="button" class="btn small" onclick={showKept}>Show {label(buffer.revision)}</button>
			{/if}
			<button type="button" class="btn small quiet" onclick={revert} data-testid="source-kept-discard">Discard them</button>
		</p>
	{/if}

	<p class="note" data-testid="source-label">
		The document of {revision === undefined ? '…' : label(revision)}, as DIL text.
		{editable
			? 'Apply replaces the source of the draft and validates it (Ctrl+Enter).'
			: design.denied
				? `Read-only: ${design.denied}`
				: 'Read-only: only the draft, or the latest version without a draft, can be changed.'}
		Edits made through the form rewrite this document in DIF's own layout, without its comments.
	</p>

	{#if source === undefined}
		<p class="note">Loading the source…</p>
	{:else}
		<div class="editor">
			<pre class="gutter" bind:this={gutter} aria-hidden="true">{Array.from({ length: lines }, (_, i) => i + 1).join('\n')}</pre>
			<label class="sr-only" for="source-text">Source of the integration</label>
			<textarea
				id="source-text"
				bind:this={area}
				value={text}
				oninput={typed}
				class="text"
				spellcheck="false"
				autocomplete="off"
				wrap="off"
				readonly={!editable}
				onscroll={sync}
				onkeydown={keydown}
				data-testid="source-text"
			></textarea>
		</div>

		{#if moved}
			<p class="warn" role="status" data-testid="source-moved">
				The source changed while you were editing it (an edit through the form, or a save). Your text is kept.
				<button type="button" class="btn small" onclick={revert}>Take the new source and lose my text</button>
			</p>
		{/if}

		{#if editable}
			<div class="actions">
				<button type="button" class="btn primary" disabled={!dirty || applying} onclick={apply} data-testid="apply-source">
					{applying ? 'Applying…' : 'Apply'}
				</button>
				<button type="button" class="btn quiet" disabled={!dirty || applying} onclick={revert}>Revert</button>
			</div>
		{/if}
		{#if problem}<p class="error" role="alert">{problem}</p>{/if}
	{/if}

	{#if validationError}
		<p class="error">{validationError}</p>
	{/if}
	{#if diagnostics.length > 0}
		<h3>Diagnostics</h3>
		<ul class="diagnostics" data-testid="source-diagnostics">
			{#each diagnostics as diagnostic, index (index)}
				<li>
					<button type="button" class="diagnostic" data-severity={diagnostic.severity} onclick={() => jump(diagnostic)} disabled={!diagnostic.line}>
						<span class="at">{diagnostic.line ? `${diagnostic.line}:${diagnostic.col ?? 1}` : '—'}</span>
						<span class="message">{diagnostic.message}</span>
						<span class="place">{diagnostic.severity}{placeOf(diagnostic) ? ` · ${placeOf(diagnostic)}` : ''}</span>
					</button>
				</li>
			{/each}
		</ul>
	{:else if showingDraft && design.draft.draft?.validation.valid}
		<p class="ok">The draft is valid.</p>
	{/if}
</div>

<style>
	.source {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.note {
		font-size: 0.82rem;
		color: var(--ink-2);
	}

	.editor {
		display: grid;
		grid-template-columns: auto minmax(0, 1fr);
		height: 22rem;
		background: var(--well);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius-s);
		overflow: hidden;
	}

	.gutter,
	.text {
		margin: 0;
		padding: 6px 8px;
		font-family: var(--mono);
		font-size: 0.8rem;
		line-height: 1.5;
	}

	.gutter {
		overflow: hidden;
		color: var(--ink-2);
		text-align: right;
		user-select: none;
		border-right: 1px solid var(--line);
	}

	.text {
		width: 100%;
		height: 100%;
		color: var(--ink);
		white-space: pre;
		background: transparent;
		border: 0;
		resize: none;
		outline: none;
	}

	.editor:focus-within {
		outline: 2px solid var(--focus);
		outline-offset: 2px;
	}

	.text[readonly] {
		color: var(--ink-2);
	}

	.actions {
		display: flex;
		gap: 6px;
	}

	.warn,
	.error {
		padding: 4px 8px;
		font-size: 0.82rem;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.error {
		background: var(--bad-wash);
		border-left-color: var(--bad);
	}

	.ok {
		font-size: 0.85rem;
	}

	h3 {
		margin: 0;
		font-size: 0.88rem;
	}

	.diagnostics {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.diagnostic {
		display: grid;
		grid-template-columns: 3.4rem minmax(0, 1fr);
		gap: 0 8px;
		width: 100%;
		padding: 4px 6px;
		font-size: 0.82rem;
		text-align: left;
		background: transparent;
		border: 1px solid transparent;
		border-radius: 4px;
		cursor: pointer;
	}

	.diagnostic:hover:not(:disabled) {
		background: var(--raised);
		border-color: var(--line-strong);
	}

	.at {
		grid-row: span 2;
		font-family: var(--mono);
		color: var(--ink-2);
	}

	.diagnostic[data-severity='error'] .at::before {
		content: '■ ';
		color: var(--bad);
	}

	.diagnostic[data-severity='warning'] .at::before {
		content: '▲ ';
		color: var(--warn);
	}

	.message {
		overflow-wrap: anywhere;
	}

	.place {
		font-size: 0.74rem;
		color: var(--ink-2);
	}
</style>
