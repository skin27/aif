<script lang="ts">
	import ApprovalIndicator from '#lib/components/assistant/ApprovalIndicator.svelte';
	import SentinelPanel from '#lib/components/SentinelPanel.svelte';
	import UserMenu from '#lib/components/UserMenu.svelte';
	import { getDesign, getFleet } from '#lib/stores/context.ts';

	// The top of the design view: where you are (breadcrumbs), which revision
	// is shown, the mode, and whether the Factory is live.
	interface Props {
		name: string;
	}

	let { name }: Props = $props();

	const design = getDesign();
	const fleet = getFleet();

	const view = $derived(design.view);
	const draft = $derived(design.draft.draft);
	const versions = $derived(design.integration.versions);
	const latest = $derived(design.integration.latest);
	const flowName = $derived(view.flow ? design.flow(view.flow)?.name : undefined);

	/** The value of the picker: `draft` or a version number. */
	const picked = $derived(design.shown.revision === undefined ? '' : String(design.shown.revision));

	/** In Trace mode: the version the selected execution ran, else the deployed one. */
	const traceDefault = $derived(design.trace?.selectedSummary?.version ?? design.integration.deployed);

	function pick(event: Event & { currentTarget: HTMLSelectElement }) {
		const value = event.currentTarget.value;
		// The default needs no parameter: the draft when there is one, else the latest;
		// in Trace mode the version of the execution, else the deployed one.
		const isDefault = design.tracing ? value === String(traceDefault) : draft ? value === 'draft' : value === String(latest);
		design.go({ rev: isDefault ? undefined : value });
	}
</script>

<header class="top">
	<nav class="crumbs" aria-label="Breadcrumbs">
		<ol>
			<li>
				<a class="brand" href="/">
					<svg viewBox="0 0 32 32" width="18" height="18" aria-hidden="true">
						<path d="M4 23 11 11l5 7 4-10 8 15" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" />
					</svg>
					Factory
				</a>
			</li>
			<li>
				{#if view.flow}
					<a href={design.href({ flow: undefined, step: undefined, select: view.flow })} data-testid="crumb-integration">{name}</a>
				{:else}
					<span aria-current="page" data-testid="crumb-integration">{name}</span>
				{/if}
			</li>
			{#if view.flow}
				<li>
					<span aria-current="page" data-testid="crumb-flow">
						{flowName ?? view.flow}
						{#if flowName}<code class="id">{view.flow}</code>{/if}
					</span>
				</li>
			{/if}
		</ol>
	</nav>

	<label class="picker">
		<span class="label">Showing</span>
		<select class="input" value={picked} onchange={pick} data-testid="revision-picker" disabled={versions.length === 0 && !draft}>
			{#if draft && !design.tracing}
				<option value="draft">Draft (on v{draft.baseVersion})</option>
			{/if}
			{#each versions as version (version.number)}
				<option value={String(version.number)}>
					v{version.number}{version.number === latest ? ', latest' : ''}{version.deployed ? ', deployed' : ''}
				</option>
			{/each}
		</select>
	</label>

	<!-- The mode is the URL's: each is a history entry, as a link would be. -->
	<div class="modes" role="group" aria-label="Mode">
		<button
			type="button"
			class="mode"
			aria-pressed={!design.tracing}
			onclick={() => !design.tracing || design.go({ mode: undefined, rev: undefined })}
			data-testid="mode-design">Design</button
		>
		<button
			type="button"
			class="mode"
			aria-pressed={design.tracing}
			aria-describedby="trace-mode-what"
			onclick={() => design.tracing || design.go({ mode: 'trace', rev: undefined })}
			data-testid="mode-trace">Trace</button
		>
		<span id="trace-mode-what" class="sr-only">Read-only: the executions of messages, their paths and their payloads.</span>
	</div>

	<ApprovalIndicator />
	<SentinelPanel />

	<p class="link" data-connection={fleet.connection} data-testid="connection">
		<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
			{#if fleet.connection === 'live'}
				<circle cx="8" cy="8" r="5" fill="currentColor" />
			{:else if fleet.connection === 'connecting'}
				<circle cx="8" cy="8" r="5" fill="none" stroke="currentColor" stroke-width="2" stroke-dasharray="3 2.2" />
			{:else}
				<path d="M8 1.8 15 14H1z" fill="none" stroke="currentColor" stroke-width="2" stroke-linejoin="round" />
			{/if}
		</svg>
		{fleet.connection === 'live' ? 'Live' : fleet.connection === 'connecting' ? 'Connecting' : 'Reconnecting'}
	</p>

	<UserMenu />
</header>

<style>
	.top {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px 18px;
		padding: 8px 16px;
		background: var(--surface);
		border-bottom: 1px solid var(--line);
	}

	.crumbs {
		flex: 1;
		min-width: 0;
	}

	.crumbs ol {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 4px;
		margin: 0;
		padding: 0;
		list-style: none;
		font-size: 0.95rem;
	}

	.crumbs li {
		display: inline-flex;
		align-items: center;
		gap: 4px;
		min-width: 0;
		white-space: nowrap;
	}

	.crumbs li + li::before {
		padding: 0 4px;
		color: var(--ink-2);
		content: '/';
	}

	.crumbs a {
		color: var(--ink);
		text-decoration: none;
		border-radius: 3px;
	}

	.crumbs a:hover {
		text-decoration: underline;
	}

	.crumbs [aria-current='page'] {
		font-weight: 650;
	}

	.brand {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-weight: 700;
	}

	.brand svg {
		color: var(--series);
	}

	.id {
		margin-left: 4px;
		font-weight: 400;
		color: var(--ink-2);
	}

	.picker {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 0.85rem;
	}

	.picker .label {
		color: var(--ink-2);
	}

	.picker select {
		width: auto;
	}

	.modes {
		display: inline-flex;
		align-items: center;
		gap: 0;
	}

	.mode {
		height: 2rem;
		padding: 0 12px;
		font-size: 0.85rem;
		font-weight: 600;
		background: transparent;
		border: 1px solid var(--line-strong);
		cursor: pointer;
	}

	.mode:first-child {
		border-radius: var(--radius-s) 0 0 var(--radius-s);
	}

	.mode:nth-child(2) {
		border-left: 0;
		border-radius: 0 var(--radius-s) var(--radius-s) 0;
	}

	.mode[aria-pressed='true'] {
		background: var(--raised);
		box-shadow: inset 0 0 0 1px var(--ink);
		border-color: var(--ink);
	}

	.mode:disabled {
		color: var(--ink-2);
		cursor: not-allowed;
		border-style: dashed;
	}

	.link {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 0.85rem;
		font-weight: 600;
		white-space: nowrap;
	}

	.link svg {
		color: var(--warn);
	}

	.link[data-connection='live'] svg {
		color: var(--ok);
	}

	.link[data-connection='connecting'] svg {
		color: var(--idle);
	}
</style>
