// The geometry of a tile's sparkline, as plain functions so that it is tested
// without a browser. The y axis always starts at zero: a rate drawn from its
// own minimum would make a steady flow look like a flat line at the bottom.

import type { StatsBucket, StatsSeries } from './api/types.ts';

export interface SparklinePoint {
	x: number;
	y: number;
}

export interface SparklineGeometry {
	/** The `d` of the line; empty when there is nothing to draw. */
	line: string;
	/** The `d` of the closed area under the line; empty when there is nothing to draw. */
	area: string;
	/** One point per value, in the same order. */
	points: SparklinePoint[];
	/** The largest value, which is the top of the scale. */
	max: number;
}

function round(value: number): number {
	return Math.round(value * 100) / 100;
}

/**
 * Lays `values` out left to right over `width`, scaled from zero at the
 * bottom to the largest value at the top, inside `pad` on every side.
 */
export function sparkline(
	values: readonly number[],
	width: number,
	height: number,
	pad = 2
): SparklineGeometry {
	if (values.length === 0) return { line: '', area: '', points: [], max: 0 };

	const clean = values.map((value) => (Number.isFinite(value) && value > 0 ? value : 0));
	const max = Math.max(...clean);
	const left = pad;
	const right = width - pad;
	const top = pad;
	const base = height - pad;
	const step = clean.length > 1 ? (right - left) / (clean.length - 1) : 0;

	const points = clean.map((value, index) => ({
		x: round(left + step * index),
		// All zero: the line lies on the baseline.
		y: round(max === 0 ? base : base - (value / max) * (base - top))
	}));

	// One value has no width of its own: draw its level across the whole chart.
	const drawn =
		points.length === 1 ? [{ x: left, y: points[0]!.y }, { x: right, y: points[0]!.y }] : points;

	const line = drawn.map((p, index) => `${index === 0 ? 'M' : 'L'}${p.x},${p.y}`).join(' ');
	const first = drawn[0]!;
	const last = drawn[drawn.length - 1]!;
	const area = `${line} L${last.x},${base} L${first.x},${base} Z`;

	return { line, area, points, max };
}

/**
 * The buckets whose minute is over. The last bucket of a series can be the
 * minute that is still running; drawn, it would end every sparkline in a dip.
 * Only the last one is ever left out, so a clock that is off cannot empty the
 * chart.
 */
export function completeBuckets(series: StatsSeries, now: Date): StatsBucket[] {
	const buckets = series.buckets;
	const last = buckets[buckets.length - 1];
	if (!last) return [];
	const end = Date.parse(last.start) + series.bucketSeconds * 1000;
	return Number.isFinite(end) && end > now.getTime() ? buckets.slice(0, -1) : buckets.slice();
}
