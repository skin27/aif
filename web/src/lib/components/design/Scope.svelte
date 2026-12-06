<script lang="ts">
	import { untrack, type Snippet } from 'svelte';
	import { beforeNavigate, goto } from '$app/navigation';
	import { page } from '$app/state';
	import { viewOf } from '#lib/design/view.ts';
	import { getApi, getFleet, getSession, getUi, setDesign } from '#lib/stores/context.ts';
	import { DesignState } from '#lib/stores/design.svelte.ts';
	import { DraftStore } from '#lib/stores/draft.svelte.ts';
	import { IntegrationStore } from '#lib/stores/integration.svelte.ts';
	import { NotesStore } from '#lib/stores/notes.svelte.ts';
	import ChatDock from '../ChatDock.svelte';
	import DesignHeader from './DesignHeader.svelte';
	import DraftBar from './DraftBar.svelte';
	import Sidebar from './Sidebar.svelte';

	// The stores of one integration, for the canvases and the sidebar below.
	interface Props {
		id: string;
		children: Snippet;
	}

	let { id, children }: Props = $props();

	const api = getApi();
	const fleet = getFleet();
	const ui = getUi();
	const session = getSession();

	// The id never changes for this component: another id is another Scope.
	const integration = untrack(() => new IntegrationStore(id, api));
	const draft = untrack(() => new DraftStore(id, api));
	const notes = untrack(() => new NotesStore(id, api));
	const design = setDesign(
		new DesignState({
			integration,
			draft,
			notes,
			view: () => viewOf(page.params, page.url.searchParams),
			where: () => window.location.pathname,
			navigate: (href, options) => void goto(href, { replace: options?.replace ?? false, reset: false }),
			denied: () => session.why('operator', 'Changing the integration')
		})
	);

	$effect(() => {
		// The loads read and write the stores' state: they must not make this effect depend on it.
		untrack(() => {
			void integration.load();
			void draft.load();
			void notes.load();
		});
		return () => {
			design.close();
			integration.close();
			draft.close();
		};
	});

	// The assistant's directives do not move a user away from unapplied text.
	$effect(() => {
		ui.unsavedWork = design.sourceDirty;
		return () => {
			ui.unsavedWork = false;
		};
	});

	// Unapplied text in the source editor is not lost without a word when the
	// integration is left.
	beforeNavigate((navigation) => {
		if (!design.sourceDirty) return;
		const staying = navigation.to?.url.pathname.startsWith(`/i/${encodeURIComponent(id)}`) ?? false;
		if (staying) return;
		if (navigation.willUnload) navigation.cancel();
		else if (!window.confirm('The source has changes that are not applied. Leave and lose them?')) navigation.cancel();
	});

	// The event stream says when the integration changed: its live counts are
	// fetched again (at most once a second), a version or a draft made
	// elsewhere is taken in, and reads that failed are tried again.
	const summary = $derived(fleet.get(id));
	$effect(() => {
		const current = summary;
		if (!current) return;
		untrack(() => {
			void integration.refreshDetail();
			if (integration.loaded && current.latestVersion !== integration.latest) void integration.loadVersions();
			integration.retryFailed();
			if (!draft.loaded) draft.loadIfDue();
			else if (!draft.busy && current.hasDraft !== (draft.draft !== undefined)) void draft.load();
		});
	});

	const name = $derived(integration.detail?.name ?? summary?.name ?? id);
	const missing = $derived(integration.problem?.status === 404 && !integration.detail);
</script>

<svelte:head>
	<title>{design.view.flow ? `${design.view.flow} · ` : ''}{name} · AIF Factory</title>
</svelte:head>

<div class="shell">
	<DesignHeader {name} />

	<div class="body">
		<div class="content">
			{#if missing}
				<main class="missing" data-testid="missing">
					<h1>No integration “{id}”</h1>
					<p>The Factory has no integration with this id.</p>
					<p><a class="btn" href="/">Back to the Factory</a></p>
				</main>
			{:else}
				<DraftBar />
				<div class="work">
					<main class="canvas" aria-label="Canvas">
						{@render children()}
					</main>
					<Sidebar />
				</div>
			{/if}
		</div>
		<!-- The same assistant as on the main view, after the sidebar. -->
		<ChatDock />
	</div>
</div>

<style>
	.shell {
		display: grid;
		grid-template-rows: auto minmax(0, 1fr);
		height: 100dvh;
	}

	.body {
		position: relative;
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		grid-template-rows: minmax(0, 1fr);
		min-height: 0;
	}

	.content {
		display: grid;
		grid-template-rows: auto minmax(0, 1fr);
		min-width: 0;
		min-height: 0;
	}

	.work {
		display: grid;
		grid-template-columns: minmax(0, 1fr) minmax(20rem, 26rem);
		min-height: 0;
	}

	.canvas {
		position: relative;
		min-width: 0;
		min-height: 0;
		background: var(--bg);
	}

	@media (max-width: 60rem) {
		.work {
			grid-template-columns: minmax(0, 1fr);
			grid-template-rows: minmax(18rem, 1fr) auto;
			overflow-y: auto;
		}
	}

	.missing {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 10px;
		margin: 14vh auto 0;
		text-align: center;
	}

	.missing h1 {
		font-size: 1.2rem;
	}

	.missing p {
		color: var(--ink-2);
	}
</style>
