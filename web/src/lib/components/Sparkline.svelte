<script lang="ts">
	import type { StatsSeries } from '#lib/api/types.ts';
	import { formatExact, formatMinute } from '#lib/format.ts';
	import { completeBuckets, sparkline } from '#lib/sparkline.ts';

	interface Props {
		/** The series of the integration; `undefined` until the first answer. */
		series?: StatsSeries;
		/** Whose chart this is, for its description. */
		name: string;
	}

	let { series, name }: Props = $props();

	// The drawing has its own coordinates and is stretched over the tile; the
	// stroke keeps its width (vector-effect).
	const WIDTH = 240;
	const HEIGHT = 60;

	const buckets = $derived(series ? completeBuckets(series, new Date()) : []);
	const shape = $derived(
		sparkline(
			buckets.map((bucket) => bucket.processed),
			WIDTH,
			HEIGHT,
			4
		)
	);
	const latest = $derived(buckets.at(-1)?.processed ?? 0);

	// The minute under the pointer, as an index into the buckets.
	let hover = $state<number>();
	const hovered = $derived(hover === undefined ? undefined : buckets[hover]);
	const marker = $derived(hover === undefined ? undefined : shape.points[hover]);

	function point(event: PointerEvent & { currentTarget: HTMLElement }) {
		if (buckets.length === 0) return;
		const box = event.currentTarget.getBoundingClientRect();
		const ratio = box.width > 0 ? (event.clientX - box.left) / box.width : 0;
		hover = Math.min(buckets.length - 1, Math.max(0, Math.round(ratio * (buckets.length - 1))));
	}

	const description = $derived(
		series === undefined
			? `${name}: processed per minute, loading`
			: shape.max === 0
				? `${name}: nothing processed in the last hour`
				: `${name}: processed per minute over the last hour, latest ${formatExact(latest)}, peak ${formatExact(shape.max)}`
	);
</script>

<div
	class="chart"
	role="img"
	aria-label={description}
	onpointermove={point}
	onpointerleave={() => (hover = undefined)}
>
	<div class="plot">
	<svg viewBox="0 0 {WIDTH} {HEIGHT}" preserveAspectRatio="none" aria-hidden="true">
		<line class="base" x1="0" y1={HEIGHT - 4} x2={WIDTH} y2={HEIGHT - 4} />
		{#if shape.line}
			<path class="area" d={shape.area} />
			<path class="line" d={shape.line} />
		{/if}
	</svg>

	{#if marker && hovered}
		<span class="hair" style:left="{(marker.x / WIDTH) * 100}%"></span>
		<span
			class="dot"
			style:left="{(marker.x / WIDTH) * 100}%"
			style:top="{(marker.y / HEIGHT) * 100}%"
		></span>
	{/if}
	</div>

	<span class="what" aria-hidden="true">processed / min</span>
	<span class="readout" aria-hidden="true">
		{#if hovered}
			{formatMinute(new Date(hovered.start))} · {formatExact(hovered.processed)}
		{:else if series === undefined}
			&nbsp;
		{:else if shape.max === 0}
			idle for an hour
		{:else}
			now {formatExact(latest)} · peak {formatExact(shape.max)}
		{/if}
	</span>
</div>

<style>
	.chart {
		position: relative;
		height: 76px;
		background: var(--well);
		border-bottom: 1px solid var(--line);
		overflow: hidden;
	}

	.plot {
		position: absolute;
		inset: 18px 0 0;
	}

	svg {
		display: block;
		width: 100%;
		height: 100%;
	}

	.base {
		stroke: var(--line);
		stroke-width: 1;
		vector-effect: non-scaling-stroke;
	}

	.line {
		fill: none;
		stroke: var(--series);
		stroke-width: 2;
		stroke-linejoin: round;
		stroke-linecap: round;
		vector-effect: non-scaling-stroke;
	}

	.area {
		fill: var(--series-fill);
		stroke: none;
	}

	.what,
	.readout {
		position: absolute;
		top: 5px;
		font-size: 0.68rem;
		line-height: 1;
		color: var(--ink-2);
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
		pointer-events: none;
	}

	.what {
		left: 10px;
		font-weight: 600;
		letter-spacing: 0.07em;
		text-transform: uppercase;
	}

	.readout {
		right: 10px;
	}

	.hair {
		position: absolute;
		top: 0;
		bottom: 0;
		width: 1px;
		background: var(--line-strong);
		pointer-events: none;
	}

	.dot {
		position: absolute;
		width: 9px;
		height: 9px;
		transform: translate(-50%, -50%);
		border-radius: 50%;
		background: var(--series);
		box-shadow: 0 0 0 2px var(--well);
		pointer-events: none;
	}
</style>
