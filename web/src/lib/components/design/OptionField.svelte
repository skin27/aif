<script lang="ts">
	import type { Edit } from '#lib/api/types.ts';
	import { currentAfter, display, fieldChange, resetChange, type Current, type Field, type FieldChange } from '#lib/design/form.ts';
	import { getUi } from '#lib/stores/context.ts';

	// One option of a step. A value is committed with Enter or by leaving the
	// field (a long text: by leaving it, or Ctrl+Enter); an empty field and
	// "Reset to default" remove the option, so that its default applies. A
	// list or an object is shown as JSON text, read-only: it is changed in the
	// source. A value the input cannot show is shown as it is written.
	interface Props {
		field: Field;
		flow: string;
		step: string;
		editable: boolean;
		/** Sends an edit; answers why it was not applied, or `undefined` when it was. */
		onedit: (edit: Edit) => Promise<string | undefined>;
	}

	let { field, flow, step, editable, onedit }: Props = $props();

	const ui = getUi();

	const id = $derived(`option-${flow}-${step}-${field.name}`.replace(/[^A-Za-z0-9_-]/g, '_'));
	const shown = $derived(display(field.value));
	const set = $derived(field.value !== undefined);
	const structured = $derived(field.json !== undefined);
	const label = $derived(field.spec?.title ?? field.name);
	const invalid = $derived(field.diagnostics.some((d) => d.severity === 'error'));
	let error = $state<string>();
	/** The value this field last sent, while that edit is on its way. */
	let sent = $state.raw<Current>();
	let sending = 0;
	/** The value of the option as far as this field knows. */
	const current = $derived<Current>(sent ?? (field.value === undefined ? {} : { value: field.value }));
	/** The switch shows the value set, or else the default. */
	const on = $derived(current.value === true || (current.value === undefined && field.spec?.default === true));
	let element: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement | HTMLButtonElement | undefined = $state();

	// A diagnostic that names this option asked for the focus.
	$effect(() => {
		const focus = ui.focus;
		if (!element || focus?.flow !== flow || focus.step !== step || focus.option !== field.name) return;
		ui.focus = undefined;
		element.scrollIntoView({ block: 'center' });
		element.focus();
	});

	async function send(change: FieldChange) {
		if ('error' in change) {
			error = change.error;
			return;
		}
		if ('unchanged' in change) {
			error = undefined;
			return;
		}
		const mine = ++sending;
		sent = currentAfter(change.edit);
		error = await onedit(change.edit);
		if (mine === sending) sent = undefined;
	}

	function commit(raw: string | boolean) {
		return send(fieldChange(flow, step, field, raw, current));
	}

	function changed(event: Event & { currentTarget: HTMLInputElement | HTMLTextAreaElement | HTMLSelectElement }) {
		const target = event.currentTarget;
		if (target instanceof HTMLInputElement && target.type === 'number' && target.validity.badInput) {
			error = field.spec?.type === 'integer' ? 'A whole number.' : 'A number.';
			return;
		}
		void commit(target.value);
	}

	function textareaKey(event: KeyboardEvent & { currentTarget: HTMLTextAreaElement }) {
		if (event.key === 'Enter' && (event.ctrlKey || event.metaKey)) {
			event.preventDefault();
			void commit(event.currentTarget.value);
		}
	}

	function reset() {
		return send(resetChange(flow, step, field, current));
	}

	const expected = $derived(
		field.spec?.enum?.length ? `one of ${field.spec.enum.map(display).join(', ')}` : field.spec?.type === 'integer' ? 'a whole number' : field.spec?.type === 'number' ? 'a number' : field.spec?.type === 'boolean' ? 'true or false' : 'text'
	);

	const describedBy = $derived(
		[structured ? `${id}-structured` : '', field.foreign ? `${id}-foreign` : '', field.spec?.description ? `${id}-help` : '', field.diagnostics.length ? `${id}-diagnostics` : '', error ? `${id}-error` : '']
			.filter(Boolean)
			.join(' ') || undefined
	);
</script>

<div class="field" data-testid="option" data-option={field.name} data-set={set ? '' : undefined} data-invalid={invalid ? '' : undefined}>
	<div class="top">
		<label for={id}>
			{label}
			{#if field.required}<span class="required">required</span>{/if}
		</label>
		{#if label !== field.name}<code class="name">{field.name}</code>{/if}
	</div>

	{#if field.input === 'json'}
		<textarea
			bind:this={element}
			{id}
			class="input json"
			rows={Math.min(8, (field.json ?? '').split('\n').length)}
			value={field.json}
			readonly
			aria-describedby={describedBy}
			aria-invalid={invalid || undefined}
			data-testid="option-json"
		></textarea>
		<p class="help" id="{id}-structured" data-testid="option-structured">
			A list or an object: shown as JSON and read-only here. Change it in the source of the integration.
		</p>
	{:else if field.input === 'switch'}
		<button
			bind:this={element}
			{id}
			type="button"
			role="switch"
			class="switch"
			aria-checked={on}
			aria-describedby={describedBy}
			disabled={!editable}
			onclick={() => void commit(!on)}
		>
			<span class="track" aria-hidden="true"><span class="thumb"></span></span>
			<span>{on ? 'On' : 'Off'}{set ? '' : ' (default)'}</span>
		</button>
	{:else if field.input === 'select'}
		<select
			bind:this={element}
			{id}
			class="input"
			value={shown}
			aria-describedby={describedBy}
			aria-invalid={invalid || undefined}
			disabled={!editable}
			onchange={changed}
		>
			<option value="">{field.hint !== undefined ? `Default (${field.hint})` : 'Not set'}</option>
			{#each field.spec?.enum ?? [] as choice (display(choice))}
				<option value={display(choice)}>{display(choice)}</option>
			{/each}
			{#if field.foreign}
				<!-- As written, though it is not one of the choices: never a blank select. -->
				<option value={shown} data-testid="foreign-choice">{shown} (not one of the choices)</option>
			{/if}
		</select>
	{:else if field.input === 'number'}
		<input
			bind:this={element}
			{id}
			class="input"
			type="number"
			min={field.spec?.minimum}
			step={field.spec?.type === 'integer' ? 1 : 'any'}
			value={shown}
			placeholder={field.hint !== undefined ? `Default: ${field.hint}` : undefined}
			aria-describedby={describedBy}
			aria-invalid={invalid || error !== undefined || undefined}
			readonly={!editable}
			onchange={changed}
		/>
	{:else if field.input === 'textarea'}
		<textarea
			bind:this={element}
			{id}
			class="input"
			rows="3"
			value={shown}
			placeholder={field.hint ? `Default: ${field.hint}` : undefined}
			aria-describedby={describedBy}
			aria-invalid={invalid || undefined}
			readonly={!editable}
			onchange={changed}
			onkeydown={textareaKey}
		></textarea>
	{:else}
		<input
			bind:this={element}
			{id}
			class="input"
			type="text"
			value={shown}
			placeholder={field.hint ? `Default: ${field.hint}` : undefined}
			aria-describedby={describedBy}
			aria-invalid={invalid || undefined}
			readonly={!editable}
			onchange={changed}
		/>
	{/if}

	{#if field.foreign}
		<p class="foreign" id="{id}-foreign" data-testid="option-foreign">
			Written as “{shown}”, which is not {expected}.
		</p>
	{/if}
	{#if field.spec?.description}
		<p class="help" id="{id}-help">{field.spec.description}</p>
	{/if}
	{#if field.diagnostics.length > 0}
		<ul class="diagnostics" id="{id}-diagnostics" data-testid="option-diagnostics">
			{#each field.diagnostics as diagnostic, index (index)}
				<li data-severity={diagnostic.severity}>{diagnostic.message}</li>
			{/each}
		</ul>
	{/if}
	{#if error}
		<p class="error" id="{id}-error" role="alert">{error}</p>
	{/if}
	{#if set && editable}
		<button type="button" class="btn quiet small reset" onclick={reset} data-testid="reset">
			{field.spec ? 'Reset to default' : 'Remove'}
		</button>
	{/if}
</div>

<style>
	.field {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.field[data-invalid] .input {
		border-color: var(--bad);
		box-shadow: inset 0 0 0 1px var(--bad);
	}

	.top {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
	}

	label {
		font-size: 0.86rem;
		font-weight: 600;
	}

	.required {
		margin-left: 6px;
		font-size: 0.7rem;
		font-weight: 600;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.name {
		font-size: 0.75rem;
		color: var(--ink-2);
	}

	.help {
		font-size: 0.78rem;
		color: var(--ink-2);
	}

	.diagnostics li,
	.error {
		padding: 3px 7px;
		font-size: 0.8rem;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.diagnostics li[data-severity='warning'] {
		background: var(--warn-wash);
		border-left-color: var(--warn);
	}

	.reset {
		align-self: flex-start;
	}

	.foreign {
		padding: 3px 7px;
		font-size: 0.8rem;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
		overflow-wrap: anywhere;
	}

	.switch {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		align-self: flex-start;
		padding: 2px;
		font-size: 0.86rem;
		background: none;
		border: 0;
		cursor: pointer;
	}

	.switch:disabled {
		cursor: not-allowed;
		color: var(--ink-2);
	}

	.track {
		position: relative;
		display: inline-block;
		width: 2.1rem;
		height: 1.15rem;
		background: var(--well);
		border: 1px solid var(--line-strong);
		border-radius: 999px;
	}

	.thumb {
		position: absolute;
		top: 2px;
		left: 2px;
		width: 0.8rem;
		height: 0.8rem;
		background: var(--ink-2);
		border-radius: 50%;
		transition: transform 120ms;
	}

	/* On: the thumb moves right and fills; the word says it too. */
	.switch[aria-checked='true'] .track {
		background: var(--raised);
		border-color: var(--ink);
	}

	.switch[aria-checked='true'] .thumb {
		background: var(--ink);
		transform: translateX(0.9rem);
	}
</style>
