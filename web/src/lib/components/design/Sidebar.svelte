<script lang="ts">
	import { TABS, TAB_LABEL, type Tab } from '#lib/design/view.ts';
	import { STEP_KIND_LABEL } from '#lib/design/graph.ts';
	import { getDesign } from '#lib/stores/context.ts';
	import ConfigPanel from './ConfigPanel.svelte';
	import InstancesPanel from './InstancesPanel.svelte';
	import NotesPanel from './NotesPanel.svelte';
	import StatsPanel from './StatsPanel.svelte';
	import VersionPanel from './VersionPanel.svelte';

	// One sidebar for the integration, a flow or a step, keyed by what is
	// selected, with five tabs. The tab is in the URL.
	const design = getDesign();

	const subject = $derived(design.subject);
	const tab = $derived(design.view.tab);
	const flow = $derived(subject.kind === 'integration' ? undefined : design.flow(subject.flow));
	const step = $derived(subject.kind === 'step' ? design.step(subject.flow, subject.step) : undefined);

	let tabs: Record<string, HTMLButtonElement> = $state({});

	function choose(next: Tab, focus = false) {
		design.go({ tab: next }, { replace: true });
		if (focus) tabs[next]?.focus();
	}

	function keydown(event: KeyboardEvent) {
		const index = TABS.indexOf(tab);
		let next: Tab | undefined;
		if (event.key === 'ArrowRight') next = TABS[(index + 1) % TABS.length];
		else if (event.key === 'ArrowLeft') next = TABS[(index - 1 + TABS.length) % TABS.length];
		else if (event.key === 'Home') next = TABS[0];
		else if (event.key === 'End') next = TABS[TABS.length - 1];
		if (!next) return;
		event.preventDefault();
		choose(next, true);
	}
</script>

<aside class="side" aria-label="Details" data-testid="sidebar" data-subject={subject.kind}>
	<header class="subject">
		{#if subject.kind === 'step'}
			<p class="kind">Step{step ? ` · ${STEP_KIND_LABEL[step.kind]}` : ''}</p>
			<h2 data-testid="subject-title">{subject.step}</h2>
			<p class="where">in flow <code>{subject.flow}</code>{#if step} · <code>{step.uri}</code>{/if}</p>
		{:else if subject.kind === 'flow'}
			<p class="kind">Flow</p>
			<h2 data-testid="subject-title">{flow?.name ?? subject.flow}</h2>
			<p class="where">
				<code>{subject.flow}</code>
				{#if !design.view.flow}
					· <a href={design.href({ flow: subject.flow, select: undefined, step: undefined })} data-testid="open-flow">Open its canvas</a>
				{/if}
			</p>
		{:else}
			<p class="kind">Integration</p>
			<h2 data-testid="subject-title">{design.integration.detail?.name ?? design.integration.id}</h2>
			<p class="where"><code>{design.integration.id}</code></p>
		{/if}
	</header>

	<!-- svelte-ignore a11y_interactive_supports_focus -->
	<div class="tabs" role="tablist" aria-label="Details of the selection" tabindex="-1" onkeydown={keydown}>
		{#each TABS as name (name)}
			<button
				type="button"
				role="tab"
				id="tab-{name}"
				class="tab"
				aria-selected={tab === name}
				aria-controls="panel-{name}"
				tabindex={tab === name ? 0 : -1}
				bind:this={tabs[name]}
				onclick={() => choose(name)}
				data-testid="tab-{name}"
			>
				{TAB_LABEL[name]}
			</button>
		{/each}
	</div>

	{#if design.sourceDirty && (subject.kind !== 'integration' || tab !== 'config')}
		<p class="kept" role="status" data-testid="source-unapplied">
			The source has changes that are not applied.
			<a href={design.href({ flow: undefined, step: undefined, select: undefined, tab: 'config' })}>Open the source</a>
		</p>
	{/if}

	<div class="panel" role="tabpanel" id="panel-{tab}" aria-labelledby="tab-{tab}" data-testid="panel-{tab}">
		{#if tab === 'config'}
			<ConfigPanel />
		{:else if tab === 'stats'}
			<StatsPanel />
		{:else if tab === 'instances'}
			<InstancesPanel />
		{:else if tab === 'version'}
			<VersionPanel />
		{:else}
			<NotesPanel />
		{/if}
	</div>
</aside>

<style>
	.side {
		display: flex;
		flex-direction: column;
		min-width: 0;
		min-height: 0;
		background: var(--surface);
		border-left: 1px solid var(--line);
	}

	.subject {
		padding: 12px 14px 8px;
	}

	.kind {
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	h2 {
		overflow: hidden;
		font-size: 1.05rem;
		font-weight: 650;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.where {
		font-size: 0.82rem;
		color: var(--ink-2);
		overflow-wrap: anywhere;
	}

	.where a {
		color: var(--ink);
	}

	.tabs {
		display: flex;
		flex-wrap: wrap;
		gap: 0 2px;
		padding: 0 10px;
		border-bottom: 1px solid var(--line);
	}

	.tab {
		padding: 7px 8px 6px;
		font-size: 0.86rem;
		font-weight: 600;
		color: var(--ink-2);
		background: none;
		border: 0;
		border-bottom: 3px solid transparent;
		cursor: pointer;
	}

	.tab:hover {
		color: var(--ink);
	}

	/* The chosen tab: ink and a heavy underline, not a colour. */
	.tab[aria-selected='true'] {
		color: var(--ink);
		border-bottom-color: var(--ink);
	}

	.kept {
		margin: 8px 14px 0;
		padding: 4px 8px;
		font-size: 0.82rem;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.kept a {
		color: var(--ink);
	}

	.panel {
		flex: 1;
		min-height: 0;
		padding: 12px 14px 20px;
		overflow-y: auto;
	}
</style>
