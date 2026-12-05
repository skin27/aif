<script lang="ts">
	import { formatAge, formatClock } from '#lib/format.ts';
	import type { ConnectionState } from '#lib/stores/fleet.svelte.ts';

	interface Props {
		connection: ConnectionState;
		/** When the live stream was lost: the tiles are the truth up to then. */
		lostAt?: Date;
		/** Whether the fleet was ever received. */
		loaded: boolean;
	}

	let { connection, lostAt, loaded }: Props = $props();

	// The age counts up only while the banner is there.
	let now = $state(Date.now());

	$effect(() => {
		if (connection === 'live') return;
		now = Date.now();
		const timer = setInterval(() => (now = Date.now()), 1000);
		return () => clearInterval(timer);
	});
</script>

<!-- Always in the page, so that a screen reader hears it fill and empty. -->
<div class="region" role="status" aria-live="polite" data-testid="banner-region">
	{#if connection === 'reconnecting'}
		<div class="banner" data-testid="banner">
			<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
				<path d="M8 1.8 15 14H1z" fill="currentColor" />
				<path d="M8 6.2v3.6M8 11.6v.4" stroke="var(--bg)" stroke-width="1.7" stroke-linecap="round" />
			</svg>
			{#if loaded && lostAt}
				<p>
					<strong>The Factory cannot be reached.</strong>
					This is the last known state, from
					<time datetime={lostAt.toISOString()}>{formatClock(lostAt)}</time>
					<!-- The age changes every second: not for the live region. -->
					<span aria-hidden="true">({formatAge(now - lostAt.getTime())})</span>. The page
					reconnects by itself.
				</p>
			{:else}
				<p>
					<strong>The Factory cannot be reached.</strong>
					Nothing to show yet. The page keeps trying by itself.
				</p>
			{/if}
		</div>
	{/if}
</div>

<style>
	.banner {
		display: flex;
		align-items: flex-start;
		gap: 10px;
		padding: 9px 16px;
		font-size: 0.9rem;
		color: var(--ink);
		background: var(--warn-wash);
		border-bottom: 1px solid color-mix(in srgb, var(--warn) 55%, var(--line));
	}

	svg {
		flex: none;
		margin-top: 2px;
		color: var(--warn);
	}

	strong {
		font-weight: 650;
	}

	time,
	span {
		font-variant-numeric: tabular-nums;
	}
</style>
