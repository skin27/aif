import { describe, expect, it } from 'vitest';
import { formatAge, formatCount, formatExact, isCompact } from './format.ts';

describe('formatCount', () => {
	it('shows every digit up to 10,000', () => {
		expect(formatCount(0)).toBe('0');
		expect(formatCount(7)).toBe('7');
		expect(formatCount(999)).toBe('999');
		expect(formatCount(1000)).toBe('1,000');
		expect(formatCount(9999)).toBe('9,999');
		expect(formatCount(10_000)).toBe('10,000');
	});

	it('is compact above 10,000', () => {
		expect(formatCount(10_001)).toBe('10K');
		expect(formatCount(12_345)).toBe('12.3K');
		expect(formatCount(48_210)).toBe('48.2K');
		expect(formatCount(999_949)).toBe('999.9K');
		expect(formatCount(1_000_000)).toBe('1M');
		expect(formatCount(1_284_530)).toBe('1.2M');
		expect(formatCount(2_500_000_000)).toBe('2.5B');
	});

	it('never reads higher than the count is', () => {
		expect(formatCount(12_399)).toBe('12.3K');
		expect(formatCount(999_999)).toBe('999.9K');
		expect(formatCount(1_999_999)).toBe('1.9M');
	});

	it('says whether it shortened', () => {
		expect(isCompact(10_000)).toBe(false);
		expect(isCompact(10_001)).toBe(true);
	});

	it('takes what is not a count for zero', () => {
		expect(formatCount(Number.NaN)).toBe('0');
		expect(formatCount(Number.POSITIVE_INFINITY)).toBe('0');
		expect(formatCount(12.9)).toBe('12');
	});
});

describe('formatExact', () => {
	it('groups the digits and keeps them all', () => {
		expect(formatExact(0)).toBe('0');
		expect(formatExact(12_345)).toBe('12,345');
		expect(formatExact(1_284_530)).toBe('1,284,530');
		expect(formatExact(9_007_199_254_740_991)).toBe('9,007,199,254,740,991');
	});
});

describe('formatAge', () => {
	it('grows from moments to days', () => {
		expect(formatAge(-50)).toBe('moments ago');
		expect(formatAge(4_999)).toBe('moments ago');
		expect(formatAge(5_000)).toBe('5 s ago');
		expect(formatAge(59_999)).toBe('59 s ago');
		expect(formatAge(60_000)).toBe('1 min ago');
		expect(formatAge(59 * 60_000)).toBe('59 min ago');
		expect(formatAge(60 * 60_000)).toBe('1 h ago');
		expect(formatAge(47 * 3_600_000)).toBe('47 h ago');
		expect(formatAge(48 * 3_600_000)).toBe('2 d ago');
	});
});
