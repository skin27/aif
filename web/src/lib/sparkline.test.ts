import { describe, expect, it } from 'vitest';
import type { StatsSeries } from './api/types.ts';
import { completeBuckets, sparkline } from './sparkline.ts';

// A drawing of 100 by 20 with 2 around it: x runs 2..98, y runs 18 (zero) up to 2 (the peak).
const W = 100;
const H = 20;

describe('sparkline', () => {
	it('draws nothing for an empty series', () => {
		expect(sparkline([], W, H)).toEqual({ line: '', area: '', points: [], max: 0 });
	});

	it('lays a series of zeros on the baseline', () => {
		const shape = sparkline([0, 0, 0], W, H);

		expect(shape.max).toBe(0);
		expect(shape.line).toBe('M2,18 L50,18 L98,18');
		expect(shape.area).toBe('M2,18 L50,18 L98,18 L98,18 L2,18 Z');
	});

	it('draws a flat series as a level line at the top of the scale', () => {
		const shape = sparkline([60, 60, 60, 60], W, H);

		expect(shape.max).toBe(60);
		expect(shape.line).toBe('M2,2 L34,2 L66,2 L98,2');
		expect(shape.area).toBe('M2,2 L34,2 L66,2 L98,2 L98,18 L2,18 Z');
	});

	it('scales a spiky series from zero to its peak', () => {
		const shape = sparkline([0, 10, 0, 40, 20], W, H);

		expect(shape.max).toBe(40);
		expect(shape.points).toEqual([
			{ x: 2, y: 18 },
			{ x: 26, y: 14 },
			{ x: 50, y: 18 },
			{ x: 74, y: 2 },
			{ x: 98, y: 10 }
		]);
		expect(shape.line).toBe('M2,18 L26,14 L50,18 L74,2 L98,10');
		expect(shape.area).toBe('M2,18 L26,14 L50,18 L74,2 L98,10 L98,18 L2,18 Z');
	});

	it('starts the scale at zero, so a high steady flow is not drawn as a low one', () => {
		const shape = sparkline([1000, 1001, 999], W, H);

		for (const point of shape.points) expect(point.y).toBeLessThan(2.1);
	});

	it('draws one value as its level across the whole width', () => {
		const shape = sparkline([5], W, H);

		expect(shape.points).toEqual([{ x: 2, y: 2 }]);
		expect(shape.line).toBe('M2,2 L98,2');
	});

	it('takes what is not a positive number for zero', () => {
		const shape = sparkline([Number.NaN, -5, 10], W, H);

		expect(shape.max).toBe(10);
		expect(shape.points.map((point) => point.y)).toEqual([18, 18, 2]);
	});

	it('keeps to two decimals', () => {
		const shape = sparkline([1, 2, 3], 10, 10, 0);

		expect(shape.line).toBe('M0,6.67 L5,3.33 L10,0');
	});
});

describe('completeBuckets', () => {
	const series: StatsSeries = {
		bucketSeconds: 60,
		buckets: [
			{ start: '2026-12-05T12:00:00Z', processed: 60, failed: 0, inFlightMax: 0 },
			{ start: '2026-12-05T12:01:00Z', processed: 60, failed: 0, inFlightMax: 0 },
			{ start: '2026-12-05T12:02:00Z', processed: 12, failed: 0, inFlightMax: 0 }
		]
	};

	it('leaves out the minute that is still running', () => {
		const buckets = completeBuckets(series, new Date('2026-12-05T12:02:12Z'));

		expect(buckets.map((bucket) => bucket.processed)).toEqual([60, 60]);
	});

	it('keeps the last minute once it is over', () => {
		expect(completeBuckets(series, new Date('2026-12-05T12:03:00Z'))).toHaveLength(3);
	});

	it('never leaves out more than one, whatever the clock says', () => {
		expect(completeBuckets(series, new Date('2026-12-05T09:00:00Z'))).toHaveLength(2);
	});

	it('is empty for an empty series', () => {
		expect(completeBuckets({ bucketSeconds: 60, buckets: [] }, new Date())).toEqual([]);
	});
});
