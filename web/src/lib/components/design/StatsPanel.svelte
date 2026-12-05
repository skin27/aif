<script lang="ts">
	import { untrack } from 'svelte';
	import type { Counters } from '#lib/api/types.ts';
	import { formatExact, formatMinute } from '#lib/format.ts';
	import { completeBuckets } from '#lib/sparkline.ts';
	import { getDesign, getFleet, getStats } from '#lib/stores/context.ts';

	// Stats: the counts and a per-minute chart of the last hour, for the
	// integration or a flow. Per step there are none yet.
	const design = getDesign();
	const fleet = getFleet();
	const stats = getStats();

	const subject = $derived(design.subject);
	const id = $derived(design.integration.id);
	const flowId = $derived(subject.kind === 'flow' ? subject.flow : undefined);

	const counters = $derived.by((): Counters | undefined => {
		if (subject.kind === 'integration') return fleet.get(id)?.counters ?? design.integration.detail?.counters;
		if (subject.kind === 'flow') return design.integration.detail?.flows.find((flow) => flow.id === subject.flow)?.counters;
		return undefined;
	});

	$effect(() => {
		if (subject.kind === 'step') return;
		const flow = flowId;
		return untrack(() => stats.watch(id, flow));
	});

	const series = $derived(subject.kind === 'step' ? undefined : stats.get(id, flowId));
	const buckets = $derived(series ? completeBuckets(series, new Date()) : []);
	const peak = $derived(Math.max(1, ...buckets.map((bucket) => bucket.processed + bucket.failed)));
	const total = $derived(buckets.reduce((sum, bucket) => sum + bucket.processed, 0));
	const failedTotal = $derived(buckets.reduce((sum, bucket) => sum + bucket.failed, 0));

	const WIDTH = 300;
	const HEIGHT = 90;
</script>

{#if subject.kind === 'step'}
	<p class="note" data-testid="step-stats">Per-step statistics come with message history in a later slice.</p>
{:else}
	<dl class="counts" data-testid="stats-counts">
		<div>
			<dt>Processed</dt>
			<dd>{counters ? formatExact(counters.processed) : '–'}</dd>
		</div>
		<div>
			<dt>Failed</dt>
			<dd>{counters ? formatExact(counters.failed) : '–'}</dd>
		</div>
		<div>
			<dt>In flight</dt>
			<dd>{counters ? formatExact(counters.inFlight) : '–'}</dd>
		</div>
	</dl>
	{#if subject.kind === 'integration'}
		<p class="note">For the integration: the sums over its entry flows, so that a message counts once.</p>
	{/if}

	<h3>Per minute, the last hour</h3>
	{#if !series}
		<p class="note">Loading…</p>
	{:else}
		<figure class="chart" data-testid="stats-chart">
			<svg
				viewBox="0 0 {WIDTH} {HEIGHT}"
				preserveAspectRatio="none"
				role="img"
				aria-label="{total === 0 ? 'Nothing processed in the last hour' : `Processed per minute over the last hour: ${formatExact(total)} in all, ${formatExact(failedTotal)} failed`}"
			>
				<line x1="0" y1={HEIGHT - 0.5} x2={WIDTH} y2={HEIGHT - 0.5} class="axis" />
				{#each buckets as bucket, index (bucket.start)}
					{@const w = WIDTH / Math.max(buckets.length, 1)}
					{@const h = (bucket.processed / peak) * (HEIGHT - 4)}
					{@const f = (bucket.failed / peak) * (HEIGHT - 4)}
					<rect class="bar" x={index * w + 0.5} y={HEIGHT - h - f} width={Math.max(w - 1, 0.5)} height={h}>
						<title>{formatMinute(new Date(bucket.start))}: {formatExact(bucket.processed)} processed, {formatExact(bucket.failed)} failed</title>
					</rect>
					{#if f > 0}
						<rect class="failed" x={index * w + 0.5} y={HEIGHT - f} width={Math.max(w - 1, 0.5)} height={f} />
					{/if}
				{/each}
			</svg>
			<figcaption>
				<span><span class="key bar-key" aria-hidden="true"></span>processed</span>
				<span><span class="key failed-key" aria-hidden="true"></span>failed (hatched)</span>
				<span class="range">{buckets[0] ? formatMinute(new Date(buckets[0].start)) : ''} – {buckets.at(-1) ? formatMinute(new Date(buckets.at(-1)!.start)) : ''}</span>
			</figcaption>
		</figure>
	{/if}
{/if}

<style>
	.note {
		font-size: 0.85rem;
		color: var(--ink-2);
	}

	.counts {
		display: grid;
		grid-template-columns: repeat(3, 1fr);
		gap: 10px;
		margin-bottom: 8px;
	}

	dt {
		font-size: 0.72rem;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	dd {
		margin: 0;
		font-size: 1.05rem;
		font-weight: 650;
		font-variant-numeric: tabular-nums;
	}

	h3 {
		margin: 14px 0 6px;
		font-size: 0.88rem;
	}

	.chart {
		margin: 0;
	}

	.chart svg {
		width: 100%;
		height: 6rem;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.axis {
		stroke: var(--line-strong);
	}

	.bar {
		fill: var(--series);
	}

	/* Failures are hatched as well as coloured. */
	.failed {
		fill: var(--bad);
		opacity: 0.85;
		stroke: var(--surface);
		stroke-width: 0.6;
		stroke-dasharray: 1.5 1.5;
	}

	figcaption {
		display: flex;
		flex-wrap: wrap;
		gap: 4px 12px;
		margin-top: 4px;
		font-size: 0.76rem;
		color: var(--ink-2);
	}

	.key {
		display: inline-block;
		width: 9px;
		height: 9px;
		margin-right: 4px;
		vertical-align: middle;
	}

	.bar-key {
		background: var(--series);
	}

	.failed-key {
		background: repeating-linear-gradient(45deg, var(--bad) 0 2px, transparent 2px 4px);
		border: 1px solid var(--bad);
	}

	.range {
		margin-left: auto;
		font-variant-numeric: tabular-nums;
	}
</style>
