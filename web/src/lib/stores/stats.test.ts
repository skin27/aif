import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { StatsSeries } from '../api/types.ts';
import { StatsStore } from './stats.svelte.ts';

function seriesOf(...processed: number[]): StatsSeries {
	return {
		bucketSeconds: 60,
		buckets: processed.map((value, index) => ({
			start: new Date(Date.UTC(2026, 11, 5, 12, index)).toISOString(),
			processed: value,
			failed: 0,
			inFlightMax: 0
		}))
	};
}

function setup(hidden = () => false) {
	const answers = new Map<string, StatsSeries | Error>();
	const stats = vi.fn(async (id: string, _query?: { minutes?: number }) => {
		const answer = answers.get(id) ?? seriesOf();
		if (answer instanceof Error) throw answer;
		return answer;
	});
	const store = new StatsStore({ api: { stats }, refreshEvery: 30_000, hidden });
	return { store, stats, answers };
}

beforeEach(() => {
	vi.useFakeTimers();
});

afterEach(() => {
	vi.useRealTimers();
});

describe('StatsStore', () => {
	it('fetches the last hour when an integration is first watched', async () => {
		const { store, stats, answers } = setup();
		answers.set('a', seriesOf(1, 2, 3));
		expect(store.get('a')).toBeUndefined();

		store.watch('a');
		await vi.advanceTimersByTimeAsync(0);

		expect(stats).toHaveBeenCalledWith('a', { minutes: 60 });
		expect(store.get('a')).toEqual(seriesOf(1, 2, 3));
	});

	it('keeps the series of a flow apart from its integration\'s, and drops both with the integration', async () => {
		const { store, stats } = setup();

		store.watch('a');
		store.watch('a', 'intake');
		await vi.advanceTimersByTimeAsync(0);

		expect(stats).toHaveBeenCalledWith('a', { minutes: 60 });
		expect(stats).toHaveBeenCalledWith('a', { minutes: 60, flow: 'intake' });
		expect(store.get('a', 'intake')).toBeDefined();
		store.retain(['b']);
		expect(store.get('a')).toBeUndefined();
		expect(store.get('a', 'intake')).toBeUndefined();
	});

	it('fetches once for two watchers of one integration', async () => {
		const { store, stats } = setup();

		store.watch('a');
		store.watch('a');
		await vi.advanceTimersByTimeAsync(0);

		expect(stats).toHaveBeenCalledTimes(1);
	});

	it('refreshes what is watched every 30 seconds', async () => {
		const { store, stats, answers } = setup();
		store.watch('a');
		store.watch('b');
		await vi.advanceTimersByTimeAsync(0);
		expect(stats).toHaveBeenCalledTimes(2);

		answers.set('a', seriesOf(9));
		await vi.advanceTimersByTimeAsync(30_000);

		expect(stats).toHaveBeenCalledTimes(4);
		expect(store.get('a')).toEqual(seriesOf(9));
	});

	it('stops refreshing what nobody watches, and keeps what it has', async () => {
		const { store, stats, answers } = setup();
		answers.set('a', seriesOf(5));
		const unwatchA = store.watch('a');
		const unwatchB = store.watch('b');
		await vi.advanceTimersByTimeAsync(0);

		unwatchA();
		unwatchA();
		await vi.advanceTimersByTimeAsync(30_000);
		expect(stats.mock.calls.filter(([id]) => id === 'a')).toHaveLength(1);
		expect(stats.mock.calls.filter(([id]) => id === 'b')).toHaveLength(2);
		expect(store.get('a')).toEqual(seriesOf(5));

		unwatchB();
		await vi.advanceTimersByTimeAsync(120_000);
		expect(stats).toHaveBeenCalledTimes(3);
		expect(vi.getTimerCount()).toBe(0);
	});

	it('keeps the last series when a refresh fails', async () => {
		const { store, answers } = setup();
		answers.set('a', seriesOf(5));
		store.watch('a');
		await vi.advanceTimersByTimeAsync(0);

		answers.set('a', new Error('unreachable'));
		await vi.advanceTimersByTimeAsync(30_000);

		expect(store.get('a')).toEqual(seriesOf(5));
	});

	it('skips the refresh of a hidden page', async () => {
		let hidden = false;
		const { store, stats } = setup(() => hidden);
		store.watch('a');
		await vi.advanceTimersByTimeAsync(0);

		hidden = true;
		await vi.advanceTimersByTimeAsync(60_000);
		expect(stats).toHaveBeenCalledTimes(1);

		hidden = false;
		await vi.advanceTimersByTimeAsync(30_000);
		expect(stats).toHaveBeenCalledTimes(2);
	});

	it('forgets the series of integrations that are gone', async () => {
		const { store } = setup();
		store.watch('a');
		store.watch('b');
		await vi.advanceTimersByTimeAsync(0);

		store.retain(['b']);

		expect(store.get('a')).toBeUndefined();
		expect(store.get('b')).toBeDefined();
	});
});
