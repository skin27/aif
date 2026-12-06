<script lang="ts">
	import '../app.css';
	import { type Snippet } from 'svelte';
	import { afterNavigate, goto } from '$app/navigation';
	import { createApi } from '#lib/api/client.ts';
	import { chatContext } from '#lib/assistant/context.ts';
	import { applyDirective, navigates } from '#lib/assistant/directive.ts';
	import SignIn from '#lib/components/SignIn.svelte';
	import { LayoutCache, workerEngine } from '#lib/design/layout.ts';
	import { describeProblem } from '#lib/problem.ts';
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
		setLayouts,
		setSentinel,
		setSession,
		setStats,
		setUi
	} from '#lib/stores/context.ts';
	import { FleetStore } from '#lib/stores/fleet.svelte.ts';
	import { SentinelStore } from '#lib/stores/sentinel.svelte.ts';
	import { SessionStore } from '#lib/stores/session.svelte.ts';
	import { StatsStore } from '#lib/stores/stats.svelte.ts';
	import { UiStore } from '#lib/stores/ui.svelte.ts';

	let { children }: { children: Snippet } = $props();

	// One owner per kind of state, made once for the whole app. Every call
	// that answers 401 tells the session: the page shows the sign-in, where
	// it is, and comes back there.
	let session: SessionStore | undefined;
	const api = setApi(createApi(undefined, { onUnauthenticated: () => session?.expire() }));
	session = setSession(new SessionStore(api));
	const signedIn = session;
	const fleet = setFleet(
		new FleetStore({
			api,
			// Asked once per version before a Play: a version the sandbox cannot grant is said so first.
			ungrantable: async (id, version) => (await api.getVersion(id, version)).ungrantable,
			// The browser gave up on the stream: perhaps the session ended (the reconnect got 401).
			onGaveUp: () => {
				if (signedIn.mode === 'oidc') void signedIn.load();
			}
		})
	);
	const ui = setUi(new UiStore(addressBar()));
	setStats(new StatsStore({ api, hidden: () => document.hidden }));
	setCatalog(new CatalogStore(api));
	setLayouts(new LayoutCache(workerEngine()));
	const changes = setChanges(new ChangesStore(api));
	const sentinel = setSentinel(new SentinelStore(api));
	const assistant = setAssistant(
		new AssistantStore({
			api,
			changes,
			// The dock starts open where there is room for it beside the tiles.
			open: window.matchMedia('(min-width: 75rem)').matches,
			context: () => chatContext(window.location, ui),
			where: () => window.location.pathname,
			me: () => signedIn.user?.id,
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

	// Who the page is comes first: nothing else is asked before it is known.
	void session.load();

	// Signed in (or open), with a role: the stream and the reads start. A
	// session that ends stops them, so that nothing retries against 401s;
	// the sign-in brings them back.
	const ready = $derived(signedIn.ready);
	$effect(() => {
		if (!ready) return;
		// Before the stream opens, so that no event is missed; every snapshot
		// (a reconnect) reads again what may have been missed.
		const stopChanges = changes.connect(fleet);
		const stopChats = assistant.connect(fleet);
		const stopSentinel = sentinel.connect(fleet);
		fleet.connect();
		void changes.load();
		void assistant.load();
		void sentinel.load();
		return () => {
			stopChanges();
			stopChats();
			stopSentinel();
			fleet.disconnect();
		};
	});

	$effect(() => () => signedIn.close());

	// Back, forward and links change the URL from outside the store; the
	// store's own writes arrive here as `goto` and are already in it. The
	// filter lives in the URL of the main view only.
	afterNavigate((navigation) => {
		if (navigation.type !== 'goto' && navigation.to?.url.pathname === '/') ui.syncFromUrl();
	});
</script>

{#if signedIn.ready}
	{@render children()}
{:else if signedIn.loaded}
	<SignIn />
{:else}
	<main class="waiting" data-testid="session-waiting">
		{#if signedIn.problem}
			<p role="alert" data-testid="session-problem">
				The Factory cannot be asked who you are: {describeProblem(signedIn.problem)}. It is asked again by itself.
			</p>
			<p><button type="button" class="btn" onclick={() => signedIn.load()}>Try again now</button></p>
		{:else}
			<p>Connecting to the Factory…</p>
		{/if}
	</main>
{/if}

<style>
	.waiting {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 10px;
		max-width: 34rem;
		margin: 18vh auto 0;
		padding: 0 16px;
		color: var(--ink-2);
		text-align: center;
	}
</style>
