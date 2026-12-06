<script lang="ts">
	import { tick } from 'svelte';
	import { describeProblem } from '#lib/problem.ts';
	import {
		boundsFieldOf,
		newest,
		scalingOf,
		singletonReason,
		validateScaling,
		wantedOf,
		type ScalingForm
	} from '#lib/scaling.ts';
	import { getDesign, getFleet, getSession } from '#lib/stores/context.ts';
	import AutoscaleForm from './AutoscaleForm.svelte';

	// Scaling of the integration: its class (a singleton with the reason) and
	// the bounds within which it may be scaled, which can be changed. A field
	// follows what the Factory says until it is typed in; what is wrong with
	// it, as typed or as the Factory refused it (at the field it names), is
	// said at the field. A Factory that sends no scaling (slice 3) gets no
	// section at all.
	const design = getDesign();
	const fleet = getFleet();
	const uid = $props.id();

	const id = $derived(design.integration.id);
	// The stream's summary or the detail, whichever changed last: the detail
	// takes the answer of Set bounds at once, the stream a moment later.
	const summary = $derived(newest(fleet.get(id), design.integration.detail));
	const scaling = $derived(scalingOf(summary));
	const wanted = $derived(wantedOf(summary));
	const busy = $derived(design.integration.settingScaling);
	const session = getSession();
	/** Why the roles of the page do not allow changing the scaling. */
	const denied = $derived(session.why('operator', 'Changing the scaling'));

	/** What is typed; `undefined` while a field follows the Factory. */
	let minTyped = $state<string>();
	let maxTyped = $state<string>();
	const minText = $derived(minTyped ?? (scaling ? String(scaling.minReplicas) : ''));
	const maxText = $derived(maxTyped ?? (scaling ? String(scaling.maxReplicas) : ''));
	const dirty = $derived(
		scaling !== undefined && (minText !== String(scaling.minReplicas) || maxText !== String(scaling.maxReplicas))
	);

	let tried = $state(false);
	let refused = $state.raw<{ min?: string; max?: string; form?: string }>({});
	let done = $state(false);
	let minInput: HTMLInputElement | undefined = $state();
	let maxInput: HTMLInputElement | undefined = $state();

	const checked = $derived<ScalingForm>(validateScaling(minText, maxText));
	// As typed once a save was tried; as refused until the next change.
	const minTypedError = $derived(tried ? checked.errors.min : undefined);
	const maxTypedError = $derived(tried ? checked.errors.max : undefined);
	const minError = $derived(minTypedError ?? refused.min);
	const maxError = $derived(maxTypedError ?? refused.max);

	function typed(field: 'min' | 'max', value: string) {
		if (field === 'min') minTyped = value;
		else maxTyped = value;
		refused = {};
		done = false;
	}

	async function save(event: SubmitEvent) {
		event.preventDefault();
		// Not `disabled` while there is nothing to set: the button keeps the focus.
		if (!dirty || busy || denied) return;
		tried = true;
		refused = {};
		done = false;
		const value = checked.value;
		if (!value) {
			await tick();
			(checked.errors.min ? minInput : maxInput)?.focus();
			return;
		}
		const problem = await design.integration.setScaling(value.minReplicas, value.maxReplicas);
		if (!design.alive) return;
		if (problem) {
			const field = boundsFieldOf(problem);
			const text = describeProblem(problem);
			refused = field === 'min' ? { min: text } : field === 'max' ? { max: text } : { form: text };
			await tick();
			if (refused.min) minInput?.focus();
			else if (refused.max) maxInput?.focus();
			return;
		}
		tried = false;
		minTyped = undefined;
		maxTyped = undefined;
		done = true;
	}

	function revert() {
		if (!dirty || busy) return;
		minTyped = undefined;
		maxTyped = undefined;
		tried = false;
		refused = {};
		done = false;
	}
</script>

{#if scaling}
	<section class="scaling" aria-labelledby="{uid}-title" data-testid="scaling">
		<h3 id="{uid}-title">Scaling</h3>
		<p class="class" data-testid="scaling-class" data-class={scaling.class}>
			<strong>{scaling.class === 'singleton' ? 'Singleton' : 'Scalable'}</strong>
			<span class="note">
				{scaling.class === 'singleton'
					? 'Two instances would each fire or poll.'
					: 'Instances share the work; a deploy replaces them one at a time.'}
			</span>
		</p>
		{#if scaling.class === 'singleton'}
			<!-- The reason names a flow and a step of the document: text, never markup. -->
			<p class="why" data-testid="scaling-reason">{singletonReason(scaling)}</p>
		{/if}
		<p class="note" data-testid="scaling-wanted">
			{wanted === undefined
				? 'How many instances it runs is not known here.'
				: `${wanted} ${wanted === 1 ? 'instance' : 'instances'} wanted.`}
			Change the number on its tile.
		</p>

		<form class="bounds" onsubmit={save} novalidate data-testid="scaling-form">
			{#if denied}<p class="note" data-testid="scaling-denied">{denied}</p>{/if}
			<div class="fields">
				<div class="field">
					<label for="{uid}-min">At least</label>
					<input
						id="{uid}-min"
						class="input"
						type="number"
						inputmode="numeric"
						min="1"
						max="100"
						step="1"
						value={minText}
						readonly={Boolean(denied)}
						oninput={(event) => typed('min', event.currentTarget.value)}
						aria-invalid={minError ? 'true' : undefined}
						aria-describedby={minError ? `${uid}-min-error` : undefined}
						bind:this={minInput}
						data-testid="scaling-min"
					/>
					{#if minError}
						<!-- A refusal of the Factory is announced; a check as typed is said at the field. -->
						<p class="field-error" id="{uid}-min-error" role={minTypedError ? undefined : 'alert'} data-testid="scaling-min-error">
							{minError}
						</p>
					{/if}
				</div>
				<div class="field">
					<label for="{uid}-max">At most</label>
					<input
						id="{uid}-max"
						class="input"
						type="number"
						inputmode="numeric"
						min="1"
						max="100"
						step="1"
						value={maxText}
						readonly={Boolean(denied)}
						oninput={(event) => typed('max', event.currentTarget.value)}
						aria-invalid={maxError ? 'true' : undefined}
						aria-describedby={maxError ? `${uid}-max-error` : undefined}
						bind:this={maxInput}
						data-testid="scaling-max"
					/>
					{#if maxError}
						<p class="field-error" id="{uid}-max-error" role={maxTypedError ? undefined : 'alert'} data-testid="scaling-max-error">
							{maxError}
						</p>
					{/if}
				</div>
			</div>
			{#if refused.form}
				<p class="error" role="alert" data-testid="scaling-problem">{refused.form}</p>
			{/if}
			{#if !denied}
			<div class="actions">
				<button
					type="submit"
					class="btn small"
					aria-disabled={!dirty || busy ? 'true' : undefined}
					aria-busy={busy ? 'true' : undefined}
					data-testid="scaling-save"
				>
					{busy ? 'Setting…' : 'Set bounds'}
				</button>
				<button
					type="button"
					class="btn small quiet"
					aria-label="Revert the bounds"
					aria-disabled={!dirty || busy ? 'true' : undefined}
					onclick={revert}
					data-testid="scaling-revert">Revert</button
				>
				<span class="done" role="status" data-testid="scaling-done">{done ? 'Bounds set.' : ''}</span>
			</div>
			{/if}
		</form>
		<AutoscaleForm {scaling} {denied} />
	</section>
{/if}

<style>
	.scaling {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding-bottom: 12px;
		margin-bottom: 12px;
		border-bottom: 1px solid var(--line);
	}

	h3 {
		margin: 0;
		font-size: 0.9rem;
	}

	.note {
		font-size: 0.82rem;
		color: var(--ink-2);
	}

	.class {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 2px 8px;
		font-size: 0.88rem;
	}

	.why {
		padding: 3px 8px;
		font-size: 0.82rem;
		overflow-wrap: anywhere;
		border-left: 2px solid var(--line-strong);
	}

	.fields {
		display: flex;
		gap: 10px;
	}

	.field {
		display: flex;
		flex: 1;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
	}

	.field label {
		font-size: 0.78rem;
		color: var(--ink-2);
	}

	.input[aria-invalid='true'] {
		border-color: var(--bad);
		box-shadow: inset 2px 0 0 var(--bad);
	}

	.field-error,
	.error {
		padding: 2px 6px;
		font-size: 0.8rem;
		overflow-wrap: anywhere;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.actions {
		display: flex;
		align-items: center;
		gap: 6px;
		margin-top: 6px;
	}

	.done {
		font-size: 0.8rem;
		color: var(--ink-2);
	}
</style>
