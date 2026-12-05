<script lang="ts">
	import '../app.css';
	import { onMount, type Snippet } from 'svelte';
	import { afterNavigate } from '$app/navigation';
	import { createApi } from '#lib/api/client.ts';
	import { addressBar } from '#lib/stores/address-bar.ts';
	import { setFleet, setStats, setUi } from '#lib/stores/context.ts';
	import { FleetStore } from '#lib/stores/fleet.svelte.ts';
	import { StatsStore } from '#lib/stores/stats.svelte.ts';
	import { UiStore } from '#lib/stores/ui.svelte.ts';

	let { children }: { children: Snippet } = $props();

	// One owner per kind of state, made once for the whole app.
	const api = createApi();
	const fleet = setFleet(new FleetStore({ api }));
	const ui = setUi(new UiStore(addressBar()));
	setStats(new StatsStore({ api, hidden: () => document.hidden }));

	onMount(() => {
		fleet.connect();
		return () => fleet.disconnect();
	});

	// Back, forward and links change the URL from outside the store; the
	// store's own writes arrive here as `goto` and are already in it.
	afterNavigate((navigation) => {
		if (navigation.type !== 'goto') ui.syncFromUrl();
	});
</script>

{@render children()}
