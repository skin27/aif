<script lang="ts">
	import { tick } from 'svelte';
	import type { IntegrationSummary, Problem, StatsSeries } from '#lib/api/types.ts';
	import { ungrantableWarning } from '#lib/capabilities.ts';
	import {
		autoscaleOf,
		autoscaleOffLabel,
		autoscaleOffSentence,
		autoscaleStepLabel,
		autoscaleStepSentence,
		lastAutoscaleOf,
		progressLabel,
		progressSentence,
		rolloutOf,
		rolloutOutcome,
		rolloutProgress,
		scalingOf
	} from '#lib/scaling.ts';
	import type { CommandProblem, FleetCommand, PlayWarning } from '#lib/stores/fleet.svelte.ts';
	import CapabilityList from './CapabilityList.svelte';
	import Count from './Count.svelte';
	import ScaleControl from './ScaleControl.svelte';
	import Sparkline from './Sparkline.svelte';
	import StateBadge from './StateBadge.svelte';

	// A tile is a function of what it is given: one summary of the fleet (its
	// scaling and rollout included), the series behind its sparkline, and what
	// hangs on its buttons.
	interface Props {
		summary: IntegrationSummary;
		series?: StatsSeries;
		/** The Play or Stop the stream has not confirmed yet. */
		pending?: FleetCommand;
		/** Why the last Play or Stop did not work. */
		problem?: CommandProblem;
		/** The stream is not live: what the tile shows is the last known state. */
		stale?: boolean;
		/** How many instances run when it runs (`replicas.wanted`). */
		wanted?: number;
		/** The number of instances asked for that the stream has not shown yet. */
		scaleTarget?: number;
		/** Why the last scale did not work. */
		scaleProblem?: Problem;
		/** Why the roles of the page do not allow Play, Stop and scaling; `undefined` when they do. */
		denied?: string;
		/** The deployed version is being checked before a Play. */
		checking?: boolean;
		/** Play was not tried: the deployed version cannot be granted. */
		warning?: PlayWarning;
		/** Turning autoscaling on again is on its way. */
		resumingAutoscale?: boolean;
		/** Why autoscaling could not be turned on again. */
		autoscaleProblem?: Problem;
		onplay: () => void;
		onstop: () => void;
		ondismiss: () => void;
		onscale?: (replicas: number) => void;
		ondismissscale?: () => void;
		onplayanyway?: () => void;
		ondismisswarning?: () => void;
		onresumeautoscale?: () => void;
		ondismissautoscale?: () => void;
	}

	let {
		summary,
		series,
		pending,
		problem,
		stale = false,
		wanted,
		scaleTarget,
		scaleProblem,
		denied,
		checking = false,
		warning,
		resumingAutoscale = false,
		autoscaleProblem,
		onplay,
		onstop,
		ondismiss,
		onscale,
		ondismissscale,
		onplayanyway,
		ondismisswarning,
		onresumeautoscale,
		ondismissautoscale
	}: Props = $props();

	const uid = $props.id();
	const scaling = $derived(scalingOf(summary));
	const autoscale = $derived(autoscaleOf(scaling));
	const lastStep = $derived(lastAutoscaleOf(scaling));
	const busy = $derived(pending !== undefined || checking);
	let commandButton: HTMLButtonElement | undefined = $state();

	/** The warning goes; the focus goes back to Play. */
	async function dismissWarning() {
		ondismisswarning?.();
		await tick();
		commandButton?.focus();
	}
	const rollout = $derived(rolloutOf(summary));
	const progress = $derived(rolloutProgress(rollout, summary.replicas));
	// After a rollout that did not complete, until the next deploy.
	const outcome = $derived(rolloutOutcome(rollout, summary.version));

	let scaleControl: ScaleControl | undefined = $state();

	/** The problem goes; the focus goes back to the number it was about. */
	async function dismissScale() {
		ondismissscale?.();
		await tick();
		scaleControl?.focus();
	}

	// The button follows what is wanted, not what is observed: an integration
	// that is wanted running offers Stop, also while it starts or has failed.
	const command = $derived<FleetCommand>(summary.desiredState === 'running' ? 'stop' : 'play');
	const verb = $derived(command === 'stop' ? 'Stop' : 'Play');
	const titleId = $derived(`tile-${summary.id}-name`);
	const reason = $derived(
		summary.state === 'degraded' || summary.state === 'failed' ? summary.reason : undefined
	);

	// Saved versions that are not deployed, and a draft, are marked on the tile.
	const saved = $derived(summary.latestVersion > summary.version ? summary.latestVersion : undefined);
	const href = $derived(`/i/${encodeURIComponent(summary.id)}`);

	function press() {
		// Not `disabled` while pending or not allowed: the button keeps the
		// focus, and a screen reader still reads why.
		if (busy || denied) return;
		if (command === 'stop') onstop();
		else onplay();
	}
</script>

<article
	class="tile"
	class:stale
	aria-labelledby={titleId}
	data-testid="tile"
	data-id={summary.id}
	data-state={summary.state}
>
	<Sparkline {series} name={summary.name} />

	<div class="body">
		<header class="caption">
			<div class="names">
				<!-- The name opens the integration; the link covers the tile, under its button. -->
				<h2 id={titleId} title={summary.name}><a class="open" {href}>{summary.name}</a></h2>
				<p class="meta">
					<StateBadge state={summary.state} />
					{#if stale}<span class="last-known">last known</span>{/if}
				</p>
			</div>

			<button
				type="button"
				class="command"
				data-command={command}
				data-pending={busy ? '' : undefined}
				data-denied={denied ? '' : undefined}
				aria-label="{verb} {summary.name}"
				aria-disabled={busy || denied ? 'true' : undefined}
				aria-busy={busy ? 'true' : undefined}
				aria-describedby={denied ? `${uid}-denied` : undefined}
				title={denied}
				onclick={press}
				bind:this={commandButton}
			>
				<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
					{#if busy}
						<g class="turn">
							<circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="2" opacity="0.3" />
							<path d="M8 2.5a5.5 5.5 0 0 1 5.5 5.5" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
						</g>
					{:else if command === 'stop'}
						<rect x="3.5" y="3.5" width="9" height="9" rx="1.5" fill="currentColor" />
					{:else}
						<path d="M4.5 2.6v10.8a.6.6 0 0 0 .9.5l8.6-5.4a.6.6 0 0 0 0-1L5.4 2.1a.6.6 0 0 0-.9.5z" fill="currentColor" />
					{/if}
				</svg>
				<span>{verb}</span>
			</button>
			{#if denied}<span class="sr-only" id="{uid}-denied" data-testid="denied">{denied}</span>{/if}
		</header>

		{#if warning}
			<div class="problem warning" role="alert" data-testid="play-warning">
				<p>
					<strong>Play not tried</strong>
					<span class="detail">{ungrantableWarning(warning.version, warning.capabilities)}</span>
				</p>
				<div class="warning-actions">
					<button type="button" class="small-btn" onclick={() => onplayanyway?.()} data-testid="play-anyway">Play anyway</button>
					<button type="button" class="small-btn" onclick={dismissWarning} data-testid="play-cancel">Cancel</button>
				</div>
			</div>
		{/if}

		{#if reason}
			<!-- A reason can quote a runtime's error. It is data: rendered as text, never as markup. -->
			<p class="reason" data-testid="reason" title={reason}>{reason}</p>
		{/if}

		{#if outcome}
			<!-- The reason may quote a runtime's error: text, never markup. -->
			<p class="reason outcome" data-testid="rollout-reason" data-phase={rollout?.phase} title={outcome}>{outcome}</p>
		{/if}

		{#if scaleProblem}
			<div class="problem" role="alert" data-testid="scale-problem" data-code={scaleProblem.code}>
				<p>
					<strong>Scale did not work: {scaleProblem.title}</strong>
					{#if scaleProblem.detail}<span class="detail">{scaleProblem.detail}</span>{/if}
				</p>
				<button type="button" class="dismiss" aria-label="Dismiss the scale problem of {summary.name}" onclick={dismissScale}>
					<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
						<path d="m3.5 3.5 9 9m0-9-9 9" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
					</svg>
				</button>
			</div>
		{/if}

		{#if problem}
			<div class="problem" role="alert" data-testid="problem">
				<div class="words">
					<p>
						<strong>{problem.command === 'stop' ? 'Stop' : 'Play'} did not work: {problem.title}</strong>
						{#if problem.detail}<span class="detail">{problem.detail}</span>{/if}
					</p>
					{#if problem.capabilities?.length}
						<p class="detail">The sandbox cannot grant:</p>
						<CapabilityList capabilities={problem.capabilities} ungrantable={problem.capabilities} testid="play-ungrantable" />
					{/if}
				</div>
				<button type="button" class="dismiss" aria-label="Dismiss the problem of {summary.name}" onclick={ondismiss}>
					<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
						<path d="m3.5 3.5 9 9m0-9-9 9" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
					</svg>
				</button>
			</div>
		{/if}

		<dl class="counts">
			<!-- Processed climbs all day: marked at most once in a while. In flight is
			     a gauge: never marked. Every new failure is marked. -->
			<Count label="Processed" name="processed" value={summary.counters.processed} emphasis="calm" />
			<Count label="In flight" name="inFlight" value={summary.counters.inFlight} emphasis="none" />
			<Count label="Failed" name="failed" value={summary.counters.failed} emphasis="every" />
		</dl>

		{#if progress}
			<!-- A line of its own: "x of y" is always there to read. -->
			<p class="rollout" data-testid="rollout-progress" title={progressSentence(progress)}>
				<svg viewBox="0 0 16 16" width="11" height="11" aria-hidden="true">
					<path d="M2 8h9M8 4.5 11.5 8 8 11.5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
				</svg>
				<span aria-hidden="true">{progressLabel(progress)}</span>
				<span class="sr-only">{progressSentence(progress)}</span>
			</p>
		{/if}

		<div class="instances">
			<span class="ready" title="{summary.replicas.ready} of {summary.replicas.desired} instances ready" data-testid="replicas">
				{summary.replicas.ready}/{summary.replicas.desired}
				<span class="unit">ready</span>
			</span>
			{#if onscale}
				<span class="scale-at">
					<ScaleControl
						bind:this={scaleControl}
						name={summary.name}
						{scaling}
						value={scaleTarget ?? wanted}
						pending={scaleTarget !== undefined}
						{denied}
						autoscaling={autoscale?.enabled === true}
						onscale={(replicas) => onscale?.(replicas)}
					/>
				</span>
			{/if}
		</div>

		{#if autoscale?.enabled}
			<p class="auto" data-testid="autoscale" data-state="on" title={lastStep ? autoscaleStepSentence(lastStep) : 'Autoscaling is on.'}>
				<span class="auto-word">Autoscale on</span>
				{#if lastStep}<span data-testid="autoscale-step" aria-hidden="true">{autoscaleStepLabel(lastStep)}</span><span class="sr-only">{autoscaleStepSentence(lastStep)}</span>{/if}
			</p>
		{:else if autoscale?.disabled}
			<div class="auto off" data-testid="autoscale" data-state="off" data-cause={autoscale.disabled.cause}>
				<span title={autoscaleOffSentence(autoscale.disabled)} aria-hidden="true">{autoscaleOffLabel(autoscale.disabled)}</span>
				<span class="sr-only">{autoscaleOffSentence(autoscale.disabled)}</span>
				{#if lastStep}<span data-testid="autoscale-step" title={autoscaleStepSentence(lastStep)} aria-hidden="true">last {autoscaleStepLabel(lastStep)}</span><span class="sr-only">{autoscaleStepSentence(lastStep)}</span>{/if}
				{#if !denied && autoscale.disabled.cause === 'scale' && scaling?.class === 'scalable'}
					<button
						type="button"
						class="small-btn"
						onclick={() => onresumeautoscale?.()}
						aria-busy={resumingAutoscale ? 'true' : undefined}
						aria-label="Turn autoscaling of {summary.name} on again"
						data-testid="autoscale-resume">{resumingAutoscale ? 'Turning on…' : 'Turn on'}</button
					>
				{/if}
			</div>
		{:else if autoscale && lastStep}
			<!-- Off by a person's choice: the last step is kept, and said. -->
			<p class="auto" data-testid="autoscale" data-state="off" title={autoscaleStepSentence(lastStep)}>
				<span class="auto-word">Autoscale off</span>
				<span data-testid="autoscale-step" aria-hidden="true">last {autoscaleStepLabel(lastStep)}</span><span class="sr-only">{autoscaleStepSentence(lastStep)}</span>
			</p>
		{/if}

		{#if autoscaleProblem}
			<div class="problem" role="alert" data-testid="autoscale-problem">
				<p>
					<strong>Autoscaling was not turned on: {autoscaleProblem.title}</strong>
					{#if autoscaleProblem.detail}<span class="detail">{autoscaleProblem.detail}</span>{/if}
				</p>
				<button type="button" class="dismiss" aria-label="Dismiss the autoscaling problem of {summary.name}" onclick={() => ondismissautoscale?.()}>
					<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
						<path d="m3.5 3.5 9 9m0-9-9 9" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
					</svg>
				</button>
			</div>
		{/if}

		<p class="foot">
			<span class="id" title="The id of the integration">{summary.id}</span>
			<span class="deploy">
				<span title="The deployed version" data-testid="deployed-version">v{summary.version}</span>
				{#if saved !== undefined}
					<span class="mark" data-testid="saved-mark" title="Version {saved} is saved and not deployed">v{saved} saved</span>
				{/if}
				{#if summary.hasDraft}
					<span class="mark draft" data-testid="draft-mark" title="The integration has a draft that is not saved">draft</span>
				{/if}
			</span>
		</p>
	</div>
</article>

<style>
	.tile {
		position: relative;
		display: flex;
		flex-direction: column;
		height: 100%;
		min-width: 0;
		overflow: hidden;
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: var(--radius);
	}

	/* What needs a look gets an edge; the badge still says it in a word. */
	.tile[data-state='degraded'] {
		border-color: color-mix(in srgb, var(--warn) 55%, var(--line));
	}

	.tile[data-state='failed'] {
		border-color: color-mix(in srgb, var(--bad) 60%, var(--line));
	}

	/* Stale is a dashed frame and a label, and a little less ink. */
	.tile.stale {
		border-style: dashed;
		border-color: var(--line-strong);
	}

	/* The chart fades; the numbers dim only as far as AA contrast allows. */
	.tile.stale :global(.chart) {
		opacity: 0.55;
		filter: grayscale(1);
	}

	.tile.stale .counts :global(dd) {
		opacity: 0.7;
	}

	.body {
		display: flex;
		flex: 1;
		flex-direction: column;
		gap: 10px;
		padding: 11px 12px 10px;
		min-width: 0;
	}

	.caption {
		display: flex;
		align-items: flex-start;
		justify-content: space-between;
		gap: 10px;
		min-width: 0;
	}

	.names {
		display: flex;
		flex-direction: column;
		gap: 4px;
		min-width: 0;
	}

	.open {
		color: inherit;
		text-decoration: none;
	}

	.open:hover {
		text-decoration: underline;
	}

	/* The whole tile opens the integration; what can be pressed on it sits above. */
	.open::after {
		position: absolute;
		inset: 0;
		z-index: 0;
		content: '';
	}

	.command,
	.problem,
	.reason,
	.counts,
	.instances,
	.foot,
	.tile :global(.chart) {
		position: relative;
		z-index: 1;
	}

	.counts,
	.instances,
	.foot,
	.reason {
		pointer-events: none;
	}

	.counts :global([title]),
	.instances [title],
	.scale-at,
	.foot [title] {
		pointer-events: auto;
	}

	.instances {
		display: flex;
		align-items: center;
		gap: 4px 10px;
		min-height: 1.45rem;
		font-size: 0.78rem;
		color: var(--ink-2);
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	.ready {
		color: var(--ink);
	}

	.unit {
		color: var(--ink-2);
	}

	.rollout {
		position: relative;
		z-index: 1;
		display: flex;
		align-items: center;
		align-self: flex-start;
		gap: 4px;
		max-width: 100%;
		padding: 1px 6px;
		font-size: 0.78rem;
		font-weight: 600;
		color: var(--ink);
		overflow-wrap: anywhere;
		border: 1px dashed var(--line-strong);
		border-radius: 4px;
		font-variant-numeric: tabular-nums;
		pointer-events: auto;
	}

	.rollout svg {
		flex: none;
		color: var(--series);
	}

	.scale-at {
		margin-left: auto;
	}

	/* A rollout that went back: as loud as a failure, framed the same way. */
	.reason.outcome {
		background: var(--bad-wash);
		border-left-color: var(--bad);
	}

	.mark {
		padding: 0 5px;
		font-weight: 600;
		color: var(--ink);
		border: 1px solid var(--line-strong);
		border-radius: 4px;
	}

	.mark.draft {
		border-style: dashed;
	}

	h2 {
		overflow: hidden;
		font-size: 1rem;
		font-weight: 650;
		line-height: 1.25;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.meta {
		display: flex;
		align-items: center;
		gap: 8px;
		min-height: 1.2rem;
	}

	.last-known {
		padding: 0 5px;
		font-size: 0.68rem;
		font-weight: 600;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
		border: 1px dashed var(--line-strong);
		border-radius: 4px;
	}

	.command {
		display: inline-flex;
		flex: none;
		align-items: center;
		gap: 6px;
		min-width: 4.6rem;
		height: 2rem;
		padding: 0 11px 0 9px;
		font-size: 0.85rem;
		font-weight: 600;
		color: var(--ink);
		background: var(--raised);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius-s);
		cursor: pointer;
		transition:
			background-color 120ms,
			border-color 120ms;
	}

	.command:hover {
		border-color: var(--ink-2);
	}

	.command:active {
		background: var(--line);
	}

	.command[data-pending] {
		color: var(--ink-2);
		cursor: progress;
		border-style: dashed;
	}

	/* Not allowed for this role: dashed and quiet, the reason in its title. */
	.command[data-denied] {
		color: var(--ink-2);
		cursor: not-allowed;
		border-style: dashed;
	}

	.auto {
		position: relative;
		z-index: 1;
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 2px 8px;
		font-size: 0.76rem;
		color: var(--ink-2);
		font-variant-numeric: tabular-nums;
	}

	.auto-word {
		padding: 0 5px;
		font-weight: 650;
		color: var(--ink);
		border: 1px solid var(--line-strong);
		border-radius: 4px;
	}

	.auto.off {
		padding: 2px 6px;
		color: var(--ink);
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.warning {
		flex-direction: column;
		background: var(--warn-wash);
		border-color: color-mix(in srgb, var(--warn) 60%, var(--line));
	}

	.warning-actions {
		display: flex;
		gap: 6px;
	}

	.words {
		display: flex;
		flex: 1;
		flex-direction: column;
		gap: 2px;
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.small-btn {
		height: 1.5rem;
		padding: 0 8px;
		font-size: 0.76rem;
		font-weight: 600;
		background: var(--raised);
		border: 1px solid var(--line-strong);
		border-radius: 4px;
		cursor: pointer;
	}

	.small-btn:hover {
		border-color: var(--ink-2);
	}

	.turn {
		transform-origin: 8px 8px;
		animation: turn 0.9s linear infinite;
	}

	@keyframes turn {
		to {
			transform: rotate(360deg);
		}
	}

	.reason {
		display: -webkit-box;
		overflow: hidden;
		padding: 6px 8px;
		font-size: 0.82rem;
		line-height: 1.35;
		overflow-wrap: anywhere;
		color: var(--ink);
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
		border-radius: 0 4px 4px 0;
		-webkit-box-orient: vertical;
		-webkit-line-clamp: 3;
		line-clamp: 3;
	}

	.tile[data-state='failed'] .reason {
		background: var(--bad-wash);
		border-left-color: var(--bad);
	}

	.problem {
		display: flex;
		align-items: flex-start;
		gap: 8px;
		padding: 6px 6px 6px 8px;
		font-size: 0.82rem;
		line-height: 1.35;
		background: var(--bad-wash);
		border: 1px solid color-mix(in srgb, var(--bad) 60%, var(--line));
		border-radius: 4px;
	}

	.problem p {
		flex: 1;
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.problem strong {
		font-weight: 650;
	}

	.detail {
		display: block;
		color: var(--ink-2);
	}

	.dismiss {
		display: grid;
		flex: none;
		place-items: center;
		width: 1.5rem;
		height: 1.5rem;
		color: var(--ink-2);
		background: none;
		border: 0;
		border-radius: 4px;
		cursor: pointer;
	}

	.dismiss:hover {
		color: var(--ink);
		background: var(--raised);
	}

	.counts {
		display: grid;
		grid-template-columns: 1.25fr 1fr 1fr;
		gap: 10px;
		margin-top: auto;
	}

	.foot {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 10px;
		padding-top: 7px;
		font-size: 0.75rem;
		color: var(--ink-2);
		border-top: 1px solid var(--line);
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	.id {
		overflow: hidden;
		font-family: var(--mono);
		text-overflow: ellipsis;
	}

	.deploy {
		display: inline-flex;
		flex: none;
		gap: 5px;
	}
</style>
