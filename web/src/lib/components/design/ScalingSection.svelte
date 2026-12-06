<script lang="ts">
	import { tick } from 'svelte';
	import type { Problem } from '#lib/api/types.ts';
	import { describeProblem } from '#lib/problem.ts';
	import { scalingOf, singletonReason, validateScaling, type ScalingForm } from '#lib/scaling.ts';
	import { getDesign, getFleet } from '#lib/stores/context.ts';

	// Scaling of the integration: its class (a singleton with the reason) and
	// the bounds within which it may be scaled, which can be changed. A field
	// follows what the Factory says until it is typed in; what is wrong with
	// it, as typed or as the Factory refused it, is said at the field.
	const design = getDesign();
	const fleet = getFleet();
	const uid = $props.id();

	const id = $derived(design.integration.id);
	const summary = $derived(fleet.get(id) ?? design.integration.detail);
	const scaling = $derived(scalingOf(summary));
	const wanted = $derived(fleet.wanted(id));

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
	const minError = $derived((tried ? checked.errors.min : undefined) ?? refused.min);
	const maxError = $derived((tried ? checked.errors.max : undefined) ?? refused.max);

	function typed(field: 'min' | 'max', value: string) {
		if (field === 'min') minTyped = value;
		else maxTyped = value;
		refused = {};
		done = false;
	}

	/** Where a refusal of the Factory belongs: a singleton's at the most, a field it names at that field. */
	function place(problem: Problem): { min?: string; max?: string; form?: string } {
		const text = describeProblem(problem);
		if (problem.code === 'singleton') return { max: text };
		const detail = `${problem.title} ${problem.detail ?? ''}`;
		const min = /minReplicas/.test(detail);
		const max = /maxReplicas/.test(detail);
		if (problem.status === 400 && min && !max) return { min: text };
		if (problem.status === 400 && max && !min) return { max: text };
		return { form: text };
	}

	async function save(event: SubmitEvent) {
		event.preventDefault();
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
			refused = place(problem);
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
		minTyped = undefined;
		maxTyped = undefined;
		tried = false;
		refused = {};
		done = false;
	}
</script>

<section class="scaling" aria-labelledby="{uid}-title" data-testid="scaling">
	<h3 id="{uid}-title">Scaling</h3>
	{#if !scaling}
		<p class="note" data-testid="scaling-absent">The Factory does not say how this integration scales.</p>
	{:else}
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
				? 'How many instances its next Play starts is not known here.'
				: `${wanted} ${wanted === 1 ? 'instance' : 'instances'} wanted.`}
			Change the number on its tile.
		</p>

		<form class="bounds" onsubmit={save} novalidate data-testid="scaling-form">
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
						oninput={(event) => typed('min', event.currentTarget.value)}
						aria-invalid={minError ? 'true' : undefined}
						aria-describedby={minError ? `${uid}-min-error` : undefined}
						bind:this={minInput}
						data-testid="scaling-min"
					/>
					{#if minError}<p class="field-error" id="{uid}-min-error" data-testid="scaling-min-error">{minError}</p>{/if}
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
						oninput={(event) => typed('max', event.currentTarget.value)}
						aria-invalid={maxError ? 'true' : undefined}
						aria-describedby={maxError ? `${uid}-max-error` : undefined}
						bind:this={maxInput}
						data-testid="scaling-max"
					/>
					{#if maxError}<p class="field-error" id="{uid}-max-error" data-testid="scaling-max-error">{maxError}</p>{/if}
				</div>
			</div>
			{#if refused.form}
				<p class="error" role="alert" data-testid="scaling-problem">{refused.form}</p>
			{/if}
			<div class="actions">
				<button
					type="submit"
					class="btn small"
					disabled={!dirty || design.integration.settingScaling}
					aria-busy={design.integration.settingScaling ? 'true' : undefined}
					data-testid="scaling-save"
				>
					{design.integration.settingScaling ? 'Setting…' : 'Set bounds'}
				</button>
				<button
					type="button"
					class="btn small quiet"
					aria-label="Revert the bounds"
					disabled={!dirty || design.integration.settingScaling}
					onclick={revert}
					data-testid="scaling-revert">Revert</button
				>
				<span class="done" role="status" data-testid="scaling-done">{done ? 'Bounds set.' : ''}</span>
			</div>
		</form>
	{/if}
</section>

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
