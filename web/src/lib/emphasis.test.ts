import { describe, expect, it } from 'vitest';
import { CALM_MS, marks } from './emphasis.ts';

const at = (now: number, lastMarkedAt?: number) => ({ now, lastMarkedAt });

describe('marks', () => {
	it('never marks a gauge', () => {
		expect(marks('none', { previous: 1, next: 7, ...at(0) })).toBe(false);
		expect(marks('none', { previous: 7, next: 1, ...at(10_000, 0) })).toBe(false);
	});

	it('marks every increase of what needs a look, however close together', () => {
		expect(marks('every', { previous: 3, next: 4, ...at(100, 50) })).toBe(true);
		expect(marks('every', { previous: 4, next: 5, ...at(150, 100) })).toBe(true);
		expect(marks('every', { previous: 5, next: 5, ...at(200, 150) })).toBe(false);
	});

	it('marks a steady climb at most once per calm spell', () => {
		expect(marks('calm', { previous: 1, next: 2, ...at(1000) })).toBe(true);
		expect(marks('calm', { previous: 2, next: 3, ...at(1500, 1000) })).toBe(false);
		expect(marks('calm', { previous: 3, next: 4, ...at(1000 + CALM_MS - 1, 1000) })).toBe(false);
		expect(marks('calm', { previous: 4, next: 5, ...at(1000 + CALM_MS, 1000) })).toBe(true);
	});

	it('does not mark a value that did not change', () => {
		expect(marks('calm', { previous: 2, next: 2, ...at(60_000) })).toBe(false);
	});
});
