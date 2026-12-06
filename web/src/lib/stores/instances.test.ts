import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Instance, IntegrationDetail } from '../api/types.ts';
import { deferred, summaryOf } from '../testing.ts';
import { InstancesStore } from './instances.svelte.ts';

function detail(id: string, instances: Instance[]): IntegrationDetail {
	return { ...summaryOf(id), flows: [], instances, createdAt: '2026-12-01T00:00:00Z' };
}

const one = (id: string, version: number): Instance => ({ id, version, state: 'ready', restarts: 0 });

beforeEach(() => {
	vi.useFakeTimers();
	vi.setSystemTime(new Date('2026-12-06T10:00:00Z'));
});

afterEach(() => {
	vi.useRealTimers();
});

describe('the instances of a rollout', () => {
	it('are read for what is followed, and again when its summary changed, at most once a second', async () => {
		const getIntegration = vi.fn(async (id: string) => detail(id, [one(`${id}-1`, 2)]));
		const store = new InstancesStore({ api: { getIntegration } });

		store.follow([{ id: 'orders', updatedAt: 't1' }]);
		await vi.waitFor(() => expect(store.get('orders')).toEqual([one('orders-1', 2)]));
		expect(getIntegration).toHaveBeenCalledTimes(1);

		// The same summary: nothing to read.
		store.follow([{ id: 'orders', updatedAt: 't1' }]);
		expect(getIntegration).toHaveBeenCalledTimes(1);

		// Changed twice within the second: one read, at its end, for the last.
		store.follow([{ id: 'orders', updatedAt: 't2' }]);
		store.follow([{ id: 'orders', updatedAt: 't3' }]);
		expect(getIntegration).toHaveBeenCalledTimes(1);
		await vi.advanceTimersByTimeAsync(1000);
		expect(getIntegration).toHaveBeenCalledTimes(2);
		await vi.advanceTimersByTimeAsync(5000);
		expect(getIntegration).toHaveBeenCalledTimes(2);
	});

	it('reads once more when the summary changed while a read was on its way', async () => {
		const answers: ReturnType<typeof deferred<IntegrationDetail>>[] = [];
		const getIntegration = vi.fn(() => {
			const answer = deferred<IntegrationDetail>();
			answers.push(answer);
			return answer.promise;
		});
		const store = new InstancesStore({ api: { getIntegration } });

		store.follow([{ id: 'orders', updatedAt: 't1' }]);
		store.follow([{ id: 'orders', updatedAt: 't2' }]);
		expect(getIntegration).toHaveBeenCalledTimes(1);
		answers[0]!.resolve(detail('orders', [one('a', 1)]));
		await vi.advanceTimersByTimeAsync(1000);

		expect(getIntegration).toHaveBeenCalledTimes(2);
		answers[1]!.resolve(detail('orders', [one('b', 2)]));
		await vi.waitFor(() => expect(store.get('orders')).toEqual([one('b', 2)]));
	});

	it('forgets what is no longer followed, and an answer that arrives after', async () => {
		const answer = deferred<IntegrationDetail>();
		const store = new InstancesStore({ api: { getIntegration: vi.fn(() => answer.promise) } });

		store.follow([{ id: 'orders', updatedAt: 't1' }]);
		store.follow([]);
		answer.resolve(detail('orders', [one('a', 1)]));
		await vi.advanceTimersByTimeAsync(0);

		expect(store.get('orders')).toBeUndefined();
	});

	it('keeps what was read when a read fails', async () => {
		let fail = false;
		const getIntegration = vi.fn(async (id: string) => {
			if (fail) throw new Error('down');
			return detail(id, [one('a', 1)]);
		});
		const store = new InstancesStore({ api: { getIntegration } });
		store.follow([{ id: 'orders', updatedAt: 't1' }]);
		await vi.waitFor(() => expect(store.get('orders')).toHaveLength(1));

		fail = true;
		await vi.advanceTimersByTimeAsync(1000);
		store.follow([{ id: 'orders', updatedAt: 't2' }]);
		await vi.advanceTimersByTimeAsync(0);

		expect(getIntegration).toHaveBeenCalledTimes(2);
		expect(store.get('orders')).toEqual([one('a', 1)]);
	});
});
