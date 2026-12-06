<script lang="ts">
	import { tick } from 'svelte';
	import type { Scaling } from '#lib/api/types.ts';
	import { describeProblem } from '#lib/problem.ts';
	import {
		autoscaleOf,
		autoscaleOffSentence,
		autoscaleStepSentence,
		lastAutoscaleOf,
		validateAutoscale
	} from '#lib/scaling.ts';
	import { getDesign } from '#lib/stores/context.ts';

	// Autoscaling of a scalable integration: a switch, the messages in flight
	// per ready instance to keep near, and the least time between two steps;
	// saved with the bounds as they are (`PUT /scaling`). It shows the last
	// step the autoscaler took, and when the Factory turned autoscaling off
	// (a person scaled by hand, or a version made it a singleton), why, with
	// a way to turn it on again. A singleton cannot autoscale. A Factory that
	// sends no autoscale (slice 5) gets nothing here.
	interface Props {
		scaling: Scaling;
		/** Why the roles of the page do not allow it; `undefined` when they do. */
		denied?: string;
	}

	let { scaling, denied }: Props = $props();

	const design = getDesign();
	const uid = $props.id();

	const autoscale = $derived(autoscaleOf(scaling));
	const last = $derived(lastAutoscaleOf(scaling));
	const busy = $derived(design.integration.settingScaling);
	const singleton = $derived(scaling.class === 'singleton');

	let enabledTyped = $state<boolean>();
	let targetTyped = $state<string>();
	let cooldownTyped = $state<string>();
	let tried = $state(false);
	let refused = $state.raw<{ target?: string; cooldown?: string; form?: string }>({});
	/** What was saved here last, said until the Factory says otherwise. */
	let done = $state<{ on: boolean; text: string }>();
	// Said only while it is still true: the stream may show autoscaling turned off since (a scale by hand).
	const doneText = $derived(
		done && autoscale && autoscale.enabled === done.on && !autoscale.disabled ? done.text : ''
	);
	let targetInput: HTMLInputElement | undefined = $state();
	let cooldownInput: HTMLInputElement | undefined = $state();

	const enabled = $derived(enabledTyped ?? autoscale?.enabled ?? false);
	const targetText = $derived(targetTyped ?? (autoscale ? String(autoscale.targetInFlight) : ''));
	const cooldownText = $derived(cooldownTyped ?? (autoscale ? String(autoscale.cooldownSeconds) : ''));
	const dirty = $derived(
		autoscale !== undefined &&
			(enabled !== autoscale.enabled ||
				targetText.trim() !== String(autoscale.targetInFlight) ||
				cooldownText.trim() !== String(autoscale.cooldownSeconds))
	);
	const checked = $derived(validateAutoscale(targetText, cooldownText));
	const targetError = $derived((tried ? checked.errors.target : undefined) ?? refused.target);
	const cooldownError = $derived((tried ? checked.errors.cooldown : undefined) ?? refused.cooldown);

	function changed() {
		refused = {};
		done = undefined;
	}

	async function send(on: boolean): Promise<boolean> {
		tried = true;
		refused = {};
		done = undefined;
		const value = checked.value;
		if (!value) {
			await tick();
			(checked.errors.target ? targetInput : cooldownInput)?.focus();
			return false;
		}
		const problem = await design.integration.setScaling(scaling.minReplicas, scaling.maxReplicas, { enabled: on, ...value });
		if (!design.alive) return false;
		if (problem) {
			const text = describeProblem(problem);
			const field = problem.field ?? '';
			refused = field.includes('targetInFlight') ? { target: text } : field.includes('cooldownSeconds') ? { cooldown: text } : { form: text };
			return false;
		}
		tried = false;
		enabledTyped = undefined;
		targetTyped = undefined;
		cooldownTyped = undefined;
		done = { on, text: on ? 'Autoscaling is on.' : 'Autoscaling is off.' };
		return true;
	}

	async function save(event: SubmitEvent) {
		event.preventDefault();
		// Not `disabled` while there is nothing to save: the button keeps the focus.
		if (!dirty || busy || denied) return;
		await send(enabled);
	}

	async function resume() {
		if (busy || denied) return;
		enabledTyped = true;
		await send(true);
	}
</script>

{#if autoscale}
	<section class="auto" aria-labelledby="{uid}-title" data-testid="autoscaling" data-enabled={autoscale.enabled ? '' : undefined}>
		<h4 id="{uid}-title">Autoscaling</h4>
		{#if singleton}
			<p class="note" data-testid="autoscale-singleton">A singleton cannot autoscale: it runs one instance only.</p>
		{/if}

		{#if autoscale.disabled}
			<div class="off" role="status" data-testid="autoscale-off" data-cause={autoscale.disabled.cause}>
				<p>{autoscaleOffSentence(autoscale.disabled)}</p>
				{#if !denied && !singleton}
					<button
						type="button"
						class="btn small"
						onclick={resume}
						aria-busy={busy ? 'true' : undefined}
						data-testid="autoscale-turn-on">Turn autoscaling on again</button
					>
				{/if}
			</div>
		{/if}

		{#if last}
			<!-- The reason is the Factory's line: text, never markup. -->
			<p class="last" data-testid="autoscale-last">{autoscaleStepSentence(last)}</p>
		{:else if autoscale.enabled}
			<p class="note" data-testid="autoscale-last-none">The autoscaler has taken no step yet.</p>
		{/if}

		{#if !singleton}
			<form class="form" onsubmit={save} novalidate data-testid="autoscale-form">
				{#if denied}<p class="note" data-testid="autoscale-denied">{denied}</p>{/if}
				<label class="switch">
					<input
						type="checkbox"
						role="switch"
						checked={enabled}
						disabled={Boolean(denied)}
						onchange={(event) => {
							enabledTyped = event.currentTarget.checked;
							changed();
						}}
						data-testid="autoscale-enabled"
					/>
					Autoscale between {scaling.minReplicas} and {scaling.maxReplicas} instances
				</label>
				<div class="fields">
					<div class="field">
						<label for="{uid}-target">Target in flight per instance</label>
						<input
							id="{uid}-target"
							class="input"
							type="number"
							inputmode="numeric"
							min="1"
							max="10000"
							value={targetText}
							readonly={Boolean(denied)}
							oninput={(event) => {
								targetTyped = event.currentTarget.value;
								changed();
							}}
							aria-invalid={targetError ? 'true' : undefined}
							aria-describedby={targetError ? `${uid}-target-error` : `${uid}-target-hint`}
							bind:this={targetInput}
							data-testid="autoscale-target"
						/>
						{#if targetError}
							<p class="field-error" id="{uid}-target-error" data-testid="autoscale-target-error">{targetError}</p>
						{:else}
							<p class="hint" id="{uid}-target-hint">Messages in flight per ready instance to keep near.</p>
						{/if}
					</div>
					<div class="field">
						<label for="{uid}-cooldown">Cooldown (seconds)</label>
						<input
							id="{uid}-cooldown"
							class="input"
							type="number"
							inputmode="numeric"
							min="30"
							max="3600"
							value={cooldownText}
							readonly={Boolean(denied)}
							oninput={(event) => {
								cooldownTyped = event.currentTarget.value;
								changed();
							}}
							aria-invalid={cooldownError ? 'true' : undefined}
							aria-describedby={cooldownError ? `${uid}-cooldown-error` : `${uid}-cooldown-hint`}
							bind:this={cooldownInput}
							data-testid="autoscale-cooldown"
						/>
						{#if cooldownError}
							<p class="field-error" id="{uid}-cooldown-error" data-testid="autoscale-cooldown-error">{cooldownError}</p>
						{:else}
							<p class="hint" id="{uid}-cooldown-hint">The least time between two steps.</p>
						{/if}
					</div>
				</div>
				{#if refused.form}<p class="field-error" role="alert" data-testid="autoscale-problem">{refused.form}</p>{/if}
				{#if !denied}
					<div class="actions">
						<button
							type="submit"
							class="btn small"
							aria-disabled={!dirty || busy ? 'true' : undefined}
							aria-busy={busy ? 'true' : undefined}
							data-testid="autoscale-save">{busy ? 'Saving…' : 'Save autoscaling'}</button
						>
						<span class="done" role="status" data-testid="autoscale-done">{doneText}</span>
					</div>
				{/if}
			</form>
		{/if}
	</section>
{/if}

<style>
	.auto {
		display: flex;
		flex-direction: column;
		gap: 6px;
		margin-top: 12px;
		padding-top: 10px;
		border-top: 1px dashed var(--line);
	}

	h4 {
		margin: 0;
		font-size: 0.86rem;
	}

	.note,
	.hint {
		font-size: 0.8rem;
		color: var(--ink-2);
	}

	.off {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 6px;
		padding: 5px 8px;
		font-size: 0.84rem;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
		overflow-wrap: anywhere;
	}

	.last {
		padding: 3px 8px;
		font-size: 0.82rem;
		overflow-wrap: anywhere;
		border-left: 2px solid var(--line-strong);
	}

	.form {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	.switch {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-size: 0.86rem;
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

	.field-error {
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
	}

	.done {
		font-size: 0.8rem;
		color: var(--ink-2);
	}
</style>
