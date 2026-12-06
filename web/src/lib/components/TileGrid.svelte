<script lang="ts">
	import type { Attachment } from 'svelte/attachments';
	import type { IntegrationSummary } from '#lib/api/types.ts';
	import { untrack } from 'svelte';
	import type { FleetStore } from '#lib/stores/fleet.svelte.ts';
	import type { InstancesStore } from '#lib/stores/instances.svelte.ts';
	import type { StatsStore } from '#lib/stores/stats.svelte.ts';
	import Tile from './Tile.svelte';

	// The grid decides which tiles exist in the page; a tile only draws what it
	// is given. It scrolls inside the nearest `[data-tile-scroller]` ancestor.
	// Today every item is rendered. Windowing for hundreds of tiles
	// belongs here and nowhere else: render a slice of `items` between two
	// spacers, from the scroll position, the column count and a fixed row
	// height (rows are `--tile-row` tall unless a tile shows a reason). The
	// observer below already tells which tiles are on screen.
	interface Props {
		/** The tiles to show, in order. */
		items: IntegrationSummary[];
		fleet: FleetStore;
		stats: StatsStore;
		instances: InstancesStore;
		/** The stream is not live. */
		stale: boolean;
	}

	let { items, fleet, stats, instances, stale }: Props = $props();

	// A rollout under way: its instances are read, so that the tile can say how
	// many of the new version are ready. Read again whenever the summary changes.
	$effect(() => {
		const rolling = items
			.filter((summary) => summary.rollout?.phase === 'progressing')
			.map((summary) => ({ id: summary.id, updatedAt: summary.updatedAt }));
		untrack(() => instances.follow(rolling));
	});
	$effect(() => () => instances.follow([]));

	// A tile's sparkline is kept fresh while the tile is on screen, or nearly.
	const unwatch = new Map<Element, () => void>();
	let observer: IntersectionObserver | undefined;

	function leave(element: Element) {
		unwatch.get(element)?.();
		unwatch.delete(element);
	}

	function seen(entries: IntersectionObserverEntry[]) {
		for (const entry of entries) {
			const id = (entry.target as HTMLElement).dataset.id;
			if (!id) continue;
			if (!entry.isIntersecting) leave(entry.target);
			else if (!unwatch.has(entry.target)) unwatch.set(entry.target, stats.watch(id));
		}
	}

	// One function for every cell, so that it runs once per cell and not again
	// when the summary of the cell is replaced. The id comes from the element.
	const onScreen: Attachment<HTMLElement> = (element) => {
		// The grid scrolls inside its scroller, not the viewport: observed
		// against the viewport, the margin would be clipped away and a tile
		// just below the fold would wait until it is on screen.
		observer ??= new IntersectionObserver(seen, {
			root: element.closest('[data-tile-scroller]'),
			rootMargin: '240px'
		});
		observer.observe(element);
		return () => {
			observer?.unobserve(element);
			leave(element);
		};
	};
</script>

<ul class="grid" aria-label="Integrations" data-testid="grid" data-stale={stale ? '' : undefined}>
	{#each items as summary (summary.id)}
		<li data-id={summary.id} {@attach onScreen}>
			<Tile
				{summary}
				{stale}
				series={stats.get(summary.id)}
				pending={fleet.pending(summary.id)}
				problem={fleet.problem(summary.id)}
				wanted={fleet.wanted(summary.id)}
				scaleTarget={fleet.scaleTarget(summary.id)}
				scaleProblem={fleet.scaleProblem(summary.id)}
				rollout={fleet.rollout(summary.id)}
				instances={summary.rollout?.phase === 'progressing' ? instances.get(summary.id) : undefined}
				onplay={() => fleet.play(summary.id)}
				onstop={() => fleet.stop(summary.id)}
				ondismiss={() => fleet.dismissProblem(summary.id)}
				onscale={(replicas) => fleet.scale(summary.id, replicas)}
				ondismissscale={() => fleet.dismissScaleProblem(summary.id)}
			/>
		</li>
	{/each}
</ul>

<style>
	.grid {
		--tile-row: 15.5rem;

		display: grid;
		grid-template-columns: repeat(auto-fill, minmax(17.5rem, 1fr));
		grid-auto-rows: minmax(var(--tile-row), auto);
		gap: var(--gap);
	}

	li {
		min-width: 0;
	}
</style>
