<script lang="ts">
	import { untrack } from 'svelte';
	import type { IntegrationState } from '#lib/api/types.ts';
	import ApprovalIndicator from '#lib/components/assistant/ApprovalIndicator.svelte';
	import ChatDock from '#lib/components/ChatDock.svelte';
	import ConnectionBanner from '#lib/components/ConnectionBanner.svelte';
	import FilterBar from '#lib/components/FilterBar.svelte';
	import SentinelPanel from '#lib/components/SentinelPanel.svelte';
	import TileGrid from '#lib/components/TileGrid.svelte';
	import UserMenu from '#lib/components/UserMenu.svelte';
	import { formatClock } from '#lib/format.ts';
	import { getFleet, getSession, getStats, getUi } from '#lib/stores/context.ts';

	const fleet = getFleet();
	const ui = getUi();
	const stats = getStats();
	const session = getSession();

	/** Why Play, Stop and scaling are not offered to this page; `undefined` when they are. */
	const denied = $derived(session.why('operator', 'Changing what runs'));

	const shown = $derived(ui.filter(fleet.integrations));
	const stale = $derived(fleet.connection !== 'live');

	const counts = $derived.by(() => {
		const count: Record<IntegrationState, number> = {
			stopped: 0,
			starting: 0,
			running: 0,
			degraded: 0,
			failed: 0,
			stopping: 0
		};
		for (const summary of fleet.integrations) count[summary.state] += 1;
		return count;
	});

	// What needs a look, for the tab title of a console that stays open all day.
	const attention = $derived(counts.failed + counts.degraded);

	// A series is dropped when its integration is gone.
	$effect(() => {
		const ids = fleet.integrations.map((summary) => summary.id);
		untrack(() => stats.retain(ids));
	});
</script>

<svelte:head>
	<title>{attention > 0 ? `(${attention}) ` : ''}AIF Factory</title>
</svelte:head>

<div class="shell">
	<header class="top">
		<h1 class="brand">
			<svg viewBox="0 0 32 32" width="22" height="22" aria-hidden="true">
				<path d="M4 23 11 11l5 7 4-10 8 15" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" />
			</svg>
			<span>AIF <span class="sub">Factory</span></span>
		</h1>

		<FilterBar {ui} {counts} total={fleet.integrations.length} shown={shown.length} />

		<ApprovalIndicator />
		<SentinelPanel />

		<p
			class="link"
			data-testid="connection"
			data-connection={fleet.connection}
			title={fleet.lastHeardAt ? `Last update from the Factory at ${formatClock(fleet.lastHeardAt)}` : undefined}
		>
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

	<div class="work">
		<!-- First in the page, last on the screen: the dock is one Tab away
		     from the filter, not behind every tile. The grid puts it on the right. -->
		<ChatDock />

		<main class="main" data-tile-scroller>
			<ConnectionBanner
				connection={fleet.connection}
				lostAt={fleet.lostAt}
				loaded={fleet.loaded}
			/>

			<div class="content">
				{#if denied}
					<p class="read-only" role="note" data-testid="read-only">
						<strong>Read only.</strong> You can look at everything. {denied}
					</p>
				{/if}
				{#if !fleet.loaded}
					{#if fleet.connection === 'connecting'}
						<p class="waiting" data-testid="waiting">Connecting to the Factory…</p>
					{/if}
				{:else if fleet.integrations.length === 0}
					<section class="empty" data-testid="empty-fleet">
						<h2>No integrations yet</h2>
						<p>Seed one when you start the Factory:</p>
						<p><code>aif serve --seed id=path</code></p>
						<p class="hint">
							<code>id</code> names the integration, <code>path</code> is its DIL document. Its tile
							appears here by itself.
						</p>
					</section>
				{:else if shown.length === 0}
					<section class="empty" data-testid="empty-filter">
						<h2>No integration matches this filter</h2>
						<p>
							{fleet.integrations.length}
							{fleet.integrations.length === 1 ? 'integration is' : 'integrations are'} hidden by it.
						</p>
						<p><button type="button" class="button" onclick={() => ui.clear()}>Clear filter</button></p>
					</section>
				{:else}
					<TileGrid items={shown} {fleet} {stats} {stale} {denied} />
				{/if}
			</div>
		</main>
	</div>
</div>

<style>
	.shell {
		display: grid;
		grid-template-rows: auto minmax(0, 1fr);
		height: 100dvh;
	}

	.top {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 8px 18px;
		padding: 8px 16px;
		background: var(--surface);
		border-bottom: 1px solid var(--line);
	}

	.brand {
		display: flex;
		align-items: center;
		gap: 8px;
		font-size: 1.05rem;
		font-weight: 700;
		letter-spacing: 0.02em;
		white-space: nowrap;
	}

	.brand svg {
		color: var(--series);
	}

	.sub {
		font-weight: 500;
		color: var(--ink-2);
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

	.work {
		position: relative;
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto;
		grid-template-rows: minmax(0, 1fr);
		min-height: 0;
	}

	/* Narrow: the filter gets a row of its own under the brand and the link. */
	@media (max-width: 48rem) {
		.top {
			justify-content: space-between;
		}

		.top > :global(.filter) {
			flex-basis: 100%;
			order: 3;
		}
	}

	.work > :global(.dock) {
		grid-column: 2;
		grid-row: 1;
	}

	.main {
		grid-column: 1;
		grid-row: 1;
		min-width: 0;
		overflow-y: auto;
	}

	.content {
		padding: 14px 16px 24px;
	}

	.read-only {
		margin-bottom: 12px;
		padding: 6px 10px;
		font-size: 0.85rem;
		background: var(--surface);
		border: 1px dashed var(--line-strong);
		border-radius: var(--radius-s);
	}

	.waiting {
		padding: 3rem 0;
		color: var(--ink-2);
		text-align: center;
	}

	.empty {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 8px;
		max-width: 34rem;
		margin: 12vh auto 0;
		padding: 28px 24px;
		text-align: center;
		border: 1px dashed var(--line-strong);
		border-radius: var(--radius);
	}

	.empty h2 {
		font-size: 1.15rem;
		font-weight: 650;
	}

	.empty p {
		color: var(--ink-2);
	}

	.empty > p > code {
		display: inline-block;
		padding: 6px 12px;
		font-size: 0.95rem;
		color: var(--ink);
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
		user-select: all;
	}

	.hint {
		font-size: 0.85rem;
	}

	.button {
		height: 2rem;
		padding: 0 12px;
		font-weight: 600;
		background: var(--raised);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius-s);
		cursor: pointer;
	}

	.button:hover {
		border-color: var(--ink-2);
	}
</style>
