<script lang="ts">
	import '../app.css';
	import { onMount, type Snippet } from 'svelte';
	import { afterNavigate } from '$app/navigation';
	import { createApi } from '#lib/api/client.ts';
	import { LayoutCache, workerEngine } from '#lib/design/layout.ts';
	import { addressBar } from '#lib/stores/address-bar.ts';
	import { CatalogStore } from '#lib/stores/catalog.svelte.ts';
	import { setApi, setCatalog, setFleet, setLayouts, setStats, setUi } from '#lib/stores/context.ts';
	import { FleetStore } from '#lib/stores/fleet.svelte.ts';
	import { StatsStore } from '#lib/stores/stats.svelte.ts';
	import { UiStore } from '#lib/stores/ui.svelte.ts';

	let { children }: { children: Snippet } = $props();

	// One owner per kind of state, made once for the whole app.
	const api = setApi(createApi());
	const fleet = setFleet(new FleetStore({ api }));
	const ui = setUi(new UiStore(addressBar()));
	setStats(new StatsStore({ api, hidden: () => document.hidden }));
	setCatalog(new CatalogStore(api));
	setLayouts(new LayoutCache(workerEngine()));

	onMount(() => {
		fleet.connect();
		return () => fleet.disconnect();
	});

	// Back, forward and links change the URL from outside the store; the
	// store's own writes arrive here as `goto` and are already in it. The
	// filter lives in the URL of the main view only.
	afterNavigate((navigation) => {
		if (navigation.type !== 'goto' && navigation.to?.url.pathname === '/') ui.syncFromUrl();
	});
</script>

{@render children()}
