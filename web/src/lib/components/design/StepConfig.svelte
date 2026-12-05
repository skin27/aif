<script lang="ts">
	import type { StepNode } from '#lib/api/types.ts';
	import { catalogStepOf, fieldChange, resetChange, stepForm, type Field, type FieldChange } from '#lib/design/form.ts';
	import { diagnosticsOf } from '#lib/design/graph.ts';
	import { getCatalog, getDesign, getUi } from '#lib/stores/context.ts';
	import OptionField from './OptionField.svelte';

	// The form of a step, generated from its catalog entry. Required options
	// and those the step sets come first, the others under "More options".
	interface Props {
		flow: string;
		step: StepNode;
	}

	let { flow, step }: Props = $props();

	const design = getDesign();
	const catalog = getCatalog();
	const ui = getUi();

	const lookup = $derived(step.catalogKind ? catalog.lookup(step.function) : undefined);
	const catalogStep = $derived(lookup?.status === 'found' ? catalogStepOf(lookup.entry, step) : undefined);
	const diagnostics = $derived(diagnosticsOf(design.content.diagnostics, flow, step.id));
	const form = $derived(stepForm(step, catalogStep, diagnostics));
	const editable = $derived(design.shown.editable);
	const named = $derived(new Set([...form.primary, ...form.more, ...form.unlisted].map((field) => field.name)));
	// Diagnostics of the step that no field shows.
	const loose = $derived(diagnostics.filter((d) => !d.option || !named.has(d.option)));

	let moreOpen = $state(false);

	// A diagnostic asked for an option under "More options": open them.
	$effect(() => {
		const focus = ui.focus;
		if (focus?.flow === flow && focus.step === step.id && form.more.some((field) => field.name === focus.option)) {
			moreOpen = true;
		}
	});

	async function send(change: FieldChange): Promise<string | undefined> {
		if ('error' in change) return change.error;
		if ('unchanged' in change) return undefined;
		const applied = await design.edit([change.edit]);
		return applied ? undefined : (design.draft.problem?.title ?? 'The change was not applied');
	}

	const commit = (field: Field, raw: string | boolean) => send(fieldChange(flow, step.id, field, raw));
	const reset = (field: Field) => send(resetChange(flow, step.id, field));
</script>

<div class="form" data-testid="step-config">
	{#if loose.length > 0}
		<ul class="loose">
			{#each loose as diagnostic, index (index)}
				<li data-severity={diagnostic.severity}>{diagnostic.message}</li>
			{/each}
		</ul>
	{/if}

	{#if !editable}
		<p class="note" data-testid="config-read-only">
			{design.draft.draft ? 'This is a saved version: read-only. Edit the draft instead.' : 'An older version: read-only. Only the latest version can be changed.'}
		</p>
	{/if}

	{#if step.catalogKind && lookup?.status === 'loading'}
		<p class="note">Loading the options of {step.function}…</p>
	{:else if lookup?.status === 'missing'}
		<p class="note">The catalog has no step “{step.function}”: its options are shown as they are written.</p>
	{:else if lookup?.status === 'failed'}
		<p class="note" role="alert">The catalog cannot be read: {lookup.problem.title}. The options are shown as they are written.</p>
	{:else if catalogStep?.description}
		<p class="description">{catalogStep.description}</p>
	{:else if !step.catalogKind}
		<p class="note">{step.kind === 'error' ? 'An error handler' : 'This step'} has no entry in the catalog: its options are shown as they are written.</p>
	{/if}

	{#if form.primary.length > 0}
		<div class="fields">
			{#each form.primary as field (field.name)}
				<OptionField {field} {flow} step={step.id} {editable} oncommit={commit} onreset={reset} />
			{/each}
		</div>
	{:else if catalogStep}
		<p class="note">The step sets no options; every option has its default.</p>
	{/if}

	{#if form.unlisted.length > 0}
		<h3>Options the catalog does not list</h3>
		<div class="fields">
			{#each form.unlisted as field (field.name)}
				<OptionField {field} {flow} step={step.id} {editable} oncommit={commit} onreset={reset} />
			{/each}
		</div>
	{/if}

	{#if form.more.length > 0}
		<details bind:open={moreOpen} data-testid="more-options">
			<summary>More options ({form.more.length})</summary>
			<div class="fields">
				{#each form.more as field (field.name)}
					<OptionField {field} {flow} step={step.id} {editable} oncommit={commit} onreset={reset} />
				{/each}
			</div>
		</details>
	{/if}

	<p class="footnote">
		A change here is saved in the draft at once. The draft is then printed in DIF's own layout, without the comments of the source.
	</p>
</div>

<style>
	.form {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.fields {
		display: flex;
		flex-direction: column;
		gap: 12px;
	}

	.description {
		font-size: 0.85rem;
		color: var(--ink-2);
	}

	.note,
	.footnote {
		font-size: 0.82rem;
		color: var(--ink-2);
	}

	h3 {
		margin: 4px 0 0;
		font-size: 0.85rem;
	}

	details > summary {
		font-size: 0.88rem;
		font-weight: 600;
		cursor: pointer;
	}

	details[open] > summary {
		margin-bottom: 10px;
	}

	.loose {
		display: flex;
		flex-direction: column;
		gap: 4px;
		font-size: 0.85rem;
	}

	.loose li {
		padding: 4px 8px;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.loose li[data-severity='warning'] {
		background: var(--warn-wash);
		border-left-color: var(--warn);
	}
</style>
