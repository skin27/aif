<script lang="ts">
	import '../app.css';
	import { onMount, type Snippet } from 'svelte';
	import { afterNavigate, goto } from '$app/navigation';
	import { createApi } from '#lib/api/client.ts';
	import { chatContext } from '#lib/assistant/context.ts';
	import { applyDirective, navigates } from '#lib/assistant/directive.ts';
	import { LayoutCache, workerEngine } from '#lib/design/layout.ts';
	import { addressBar } from '#lib/stores/address-bar.ts';
	import { AssistantStore } from '#lib/stores/assistant.svelte.ts';
	import { CatalogStore } from '#lib/stores/catalog.svelte.ts';
	import { ChangesStore } from '#lib/stores/changes.svelte.ts';
	import {
		setApi,
		setAssistant,
		setCatalog,
		setChanges,
		setFleet,
		setInstances,
		setLayouts,
		setStats,
		setUi
	} from '#lib/stores/context.ts';
	import { FleetStore } from '#lib/stores/fleet.svelte.ts';
	import { InstancesStore } from '#lib/stores/instances.svelte.ts';
	import { StatsStore } from '#lib/stores/stats.svelte.ts';
	import { UiStore } from '#lib/stores/ui.svelte.ts';

	let { children }: { children: Snippet } = $props();

	// One owner per kind of state, made once for the whole app.
	const api = setApi(createApi());
	const fleet = setFleet(new FleetStore({ api }));
	const ui = setUi(new UiStore(addressBar()));
	setStats(new StatsStore({ api, hidden: () => document.hidden }));
	setInstances(new InstancesStore({ api }));
	setCatalog(new CatalogStore(api));
	setLayouts(new LayoutCache(workerEngine()));
	const changes = setChanges(new ChangesStore(api));
	const assistant = setAssistant(
		new AssistantStore({
			api,
			changes,
			// The dock starts open where there is room for it beside the tiles.
			open: window.matchMedia('(min-width: 75rem)').matches,
			context: () => chatContext(window.location, ui),
			where: () => window.location.pathname,
			// A modal dialog is open, or leaving would ask about unsaved work: the
			// directive is offered as a button instead.
			held: (directive) =>
				document.querySelector('dialog[open]') !== null ||
				(ui.unsavedWork && navigates(directive, window.location.pathname)),
			directive: (directive) =>
				applyDirective(directive, {
					ui,
					where: () => window.location.pathname,
					navigate: (href) => goto(href)
				})
		})
	);

	onMount(() => {
		// Before the stream opens, so that no event is missed; every snapshot
		// (a reconnect) reads again what may have been missed.
		const stopChanges = changes.connect(fleet);
		const stopChats = assistant.connect(fleet);
		fleet.connect();
		void changes.load();
		void assistant.load();
		return () => {
			stopChanges();
			stopChats();
			fleet.disconnect();
		};
	});

	// Back, forward and links change the URL from outside the store; the
	// store's own writes arrive here as `goto` and are already in it. The
	// filter lives in the URL of the main view only.
	afterNavigate((navigation) => {
		if (navigation.type !== 'goto' && navigation.to?.url.pathname === '/') ui.syncFromUrl();
	});
</script>

{@render children()}
