<script lang="ts">
	import type { Scaling } from '#lib/api/types.ts';
	import { scaleControl, scaleKey } from '#lib/scaling.ts';

	// How many instances should run: minus, the number, plus. The number is a
	// spin button, one Tab stop: the arrows step it, Home and End go to the
	// bounds. The two buttons are for the pointer. A singleton shows its one
	// instance, disabled, with the reason; so does a number that is not known.
	// Nothing is shown when the Factory does not say how the integration scales.
	interface Props {
		/** The name of the integration, for the labels. */
		name: string;
		scaling: Scaling | undefined;
		/** The number wanted: the target on its way, else what the Factory says. */
		value: number | undefined;
		/** A number asked for is on its way or not shown by the stream yet. */
		pending?: boolean;
		/** Why the roles of the page do not allow scaling; `undefined` when they do. */
		denied?: string;
		/** Autoscaling is on: a number set by hand turns it off. */
		autoscaling?: boolean;
		onscale: (replicas: number) => void;
	}

	let { name, scaling, value, pending = false, denied, autoscaling = false, onscale }: Props = $props();

	const uid = $props.id();
	const control = $derived(scaleControl(scaling, value, denied));
	const hint = $derived(
		control.shown && !control.disabled
			? `From ${control.min} to ${control.max} instances${autoscaling ? '. Autoscaling is on: setting a number by hand turns it off.' : ''}`
			: undefined
	);
	let spin: HTMLElement | undefined = $state();

	/** Puts the focus on the number, as after a problem with it was dismissed. */
	export function focus() {
		spin?.focus();
	}

	function ask(replicas: number | undefined) {
		if (replicas === undefined) return;
		onscale(replicas);
	}

	function keydown(event: KeyboardEvent) {
		const next = scaleKey(control, event.key);
		if (['ArrowUp', 'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) event.preventDefault();
		ask(next);
	}
</script>

{#if control.shown}
	<!-- Only the spin button is named: the two buttons have names of their own. -->
	<div
		class="scale"
		data-testid="scale"
		data-pending={pending ? '' : undefined}
		data-disabled={control.disabled ? '' : undefined}
		data-class={scaling?.class}
		title={control.disabled ?? hint}
	>
		<button
			type="button"
			class="step"
			tabindex="-1"
			aria-label="One instance fewer for {name}"
			disabled={control.less === undefined}
			onclick={() => ask(control.less)}
			data-testid="scale-less"
		>
			<svg viewBox="0 0 16 16" width="10" height="10" aria-hidden="true"><path d="M3 8h10" stroke="currentColor" stroke-width="2" stroke-linecap="round" /></svg>
		</button>
		<span
			class="value"
			role="spinbutton"
			tabindex="0"
			aria-label="Instances of {name}"
			aria-valuenow={control.value}
			aria-valuemin={control.min}
			aria-valuemax={control.max}
			aria-valuetext={control.value === undefined
				? 'not known'
				: `${control.value} ${control.value === 1 ? 'instance' : 'instances'}${pending ? ', being set' : ''}`}
			aria-disabled={control.disabled ? 'true' : undefined}
			aria-busy={pending ? 'true' : undefined}
			aria-describedby={control.disabled ? `${uid}-why` : undefined}
			onkeydown={keydown}
			bind:this={spin}
			data-testid="scale-value">{control.value ?? '–'}</span
		>
		<button
			type="button"
			class="step"
			tabindex="-1"
			aria-label="One instance more for {name}"
			disabled={control.more === undefined}
			onclick={() => ask(control.more)}
			data-testid="scale-more"
		>
			<svg viewBox="0 0 16 16" width="10" height="10" aria-hidden="true"><path d="M3 8h10M8 3v10" stroke="currentColor" stroke-width="2" stroke-linecap="round" /></svg>
		</button>
		{#if control.disabled}
			{#if scaling?.class === 'singleton'}<span class="word" aria-hidden="true">singleton</span>{/if}
			<span class="sr-only" id="{uid}-why" data-testid="scale-why">{control.disabled}</span>
		{/if}
	</div>
{/if}

<style>
	.scale {
		display: inline-flex;
		align-items: center;
		gap: 2px;
		font-variant-numeric: tabular-nums;
	}

	.step {
		display: grid;
		place-items: center;
		width: 1.35rem;
		height: 1.35rem;
		padding: 0;
		color: var(--ink);
		background: var(--raised);
		border: 1px solid var(--line-strong);
		border-radius: 4px;
		cursor: pointer;
	}

	.step:hover:not(:disabled) {
		border-color: var(--ink-2);
	}

	.step:disabled {
		color: var(--ink-2);
		cursor: not-allowed;
		border-style: dashed;
		opacity: 0.7;
	}

	.value {
		min-width: 1.6rem;
		padding: 0 4px;
		font-size: 0.82rem;
		font-weight: 650;
		line-height: 1.3rem;
		color: var(--ink);
		text-align: center;
		border: 1px solid transparent;
		border-radius: 4px;
	}

	/* On its way: a dashed frame, never colour alone. */
	.scale[data-pending] .value {
		border-style: dashed;
		border-color: var(--line-strong);
	}

	.scale[data-disabled] .value {
		color: var(--ink-2);
	}

	.word {
		margin-left: 4px;
		padding: 0 4px;
		font-size: 0.68rem;
		font-weight: 600;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--ink-2);
		border: 1px solid var(--line);
		border-radius: 3px;
	}
</style>
