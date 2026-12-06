import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client.ts';
import type { TraceList } from '../api/types.ts';
import { deferred, fakeEventSources } from '../testing.ts';
import { failedOrder, message, summary } from '../trace/fixtures.ts';
import { TraceStore, type TraceApi } from './trace.svelte.ts';

const list = (traces = [summary('a', { endedAt: '2026-12-06T10:00:01Z' })], changes: Partial<TraceList> = {}): TraceList => ({
	traces,
	instances: [{ instance: 'orders-v1-a', answered: true }],
	complete: true,
	...changes
});

function api(overrides: Partial<TraceApi> = {}) {
	return {
		listTraces: vi.fn(async () => list()),
		getTrace: vi.fn(async () => failedOrder()),
		getTraceState: vi.fn(async () => ({ state: 's10', transition: failedOrder().transitions[9]!, message: message() })),
		...overrides
	} satisfies TraceApi;
}

const ids = (store: TraceStore) => store.rows.map((row) => (row.kind === 'trace' ? row.trace.id : 'gap'));

afterEach(() => {
	vi.useRealTimers();
});

describe('the trace store', () => {
	it('opens the stream before it reads the list, and merges both by id, newest first', async () => {
		const streams = fakeEventSources();
		const reading = deferred<TraceList>();
		const calls = api({ listTraces: vi.fn(() => reading.promise) });
		const store = new TraceStore('orders', { api: calls, eventSource: streams.open });
		store.start();
		expect(streams.latest.url).toBe('/api/integrations/orders/trace-events');
		expect(calls.listTraces).toHaveBeenCalledWith('orders', { limit: 100 });

		// An execution that ends while the list is read is not lost.
		streams.latest.emit('trace.appended', summary('b', { endedAt: '2026-12-06T10:00:05Z' }));
		reading.resolve(list([summary('a', { endedAt: '2026-12-06T10:00:01Z' }), summary('b', { endedAt: '2026-12-06T10:00:05Z' })]));
		await vi.waitFor(() => expect(store.loaded).toBe(true));
		expect(ids(store)).toEqual(['b', 'a']);
		expect(store.live).toBe('live');
	});

	it('appends live by id, and shows a gap as a gap', async () => {
		const streams = fakeEventSources();
		const store = new TraceStore('orders', { api: api(), eventSource: streams.open, now: () => new Date('2026-12-06T10:00:02Z') });
		store.start();
		await vi.waitFor(() => expect(store.loaded).toBe(true));
		streams.latest.emit('trace.gap', { instance: 'orders-v1-a', reason: 'expired' });
		streams.latest.emit('trace.gap', { instance: 'orders-v1-a', reason: 'behind' });
		streams.latest.emit('trace.gap', { instance: 'orders-v1-a', reason: 'unknown' });
		streams.latest.emit('trace.appended', summary('c', { endedAt: '2026-12-06T10:00:03Z' }));
		streams.latest.emit('trace.appended', summary('c', { endedAt: '2026-12-06T10:00:03Z', status: 'failed' }));
		// What is not a summary or a gap is ignored.
		streams.latest.emit('trace.appended', { nothing: true });
		streams.latest.emitRaw('trace.gap', 'not json');
		expect(ids(store)).toEqual(['c', 'gap', 'gap', 'a']);
		expect(store.rows.filter((row) => row.kind === 'gap').map((row) => (row.kind === 'gap' ? row.gap.reason : ''))).toEqual(['behind', 'expired']);
		expect(store.traces.find((trace) => trace.id === 'c')?.status).toBe('failed');
	});

	it('filters: the list is read again with the filter, the stream opened again with it; the message id is matched here', async () => {
		const streams = fakeEventSources();
		const calls = api();
		const store = new TraceStore('orders', { api: calls, eventSource: streams.open });
		store.start();
		await vi.waitFor(() => expect(store.loaded).toBe(true));
		store.setFilter({ status: 'failed', flow: 'fulfil', message: 'ORD-7' });
		expect(streams.latest.url).toBe('/api/integrations/orders/trace-events?flow=fulfil&status=failed');
		expect(streams.sources[0]!.readyState).toBe(2);
		expect(calls.listTraces).toHaveBeenLastCalledWith('orders', { status: 'failed', flow: 'fulfil', message: 'ORD-7', limit: 100 });
		await vi.waitFor(() => expect(store.loaded).toBe(true));
		streams.latest.emit('trace.appended', summary('x', { status: 'failed', flow: 'fulfil', messageId: 'ORD-8' }));
		streams.latest.emit('trace.appended', summary('y', { status: 'failed', flow: 'fulfil', messageId: 'ORD-7', endedAt: '2026-12-06T11:00:00Z' }));
		expect(ids(store)).toEqual(['y', 'a']);
		// The same filter again reads nothing.
		store.setFilter({ status: 'failed', flow: 'fulfil ', message: 'ORD-7' });
		expect(calls.listTraces).toHaveBeenCalledTimes(2);
	});

	it('says which instances did not answer', async () => {
		const store = new TraceStore('pricing', {
			api: api({
				listTraces: vi.fn(async () =>
					list([], { instances: [{ instance: 'p-a', answered: true }, { instance: 'p-b', answered: false, reason: 'timeout' }], complete: false })
				)
			}),
			eventSource: fakeEventSources().open
		});
		store.start();
		await vi.waitFor(() => expect(store.loaded).toBe(true));
		expect(store.complete).toBe(false);
		expect(store.silent).toEqual([{ instance: 'p-b', answered: false, reason: 'timeout' }]);
	});

	it('reads the list again when a dropped stream is back', async () => {
		const streams = fakeEventSources();
		const calls = api();
		const store = new TraceStore('orders', { api: calls, eventSource: streams.open });
		store.start();
		await vi.waitFor(() => expect(store.loaded).toBe(true));
		streams.latest.fail();
		expect(store.live).toBe('reconnecting');
		streams.latest.emit('open', {});
		expect(store.live).toBe('live');
		expect(calls.listTraces).toHaveBeenCalledTimes(2);
	});

	it('selects an execution with its related executions, and lights its path from the answer, without its replays', async () => {
		const calls = api();
		const store = new TraceStore('orders', { api: calls, eventSource: fakeEventSources().open });
		// Whether the list knows it or not: the answer's exec says which execution it is.
		store.select('unknown');
		expect(store.selectedLoading).toBe(true);
		await vi.waitFor(() => expect(store.selected).toBeDefined());
		expect(calls.getTrace).toHaveBeenCalledWith('orders', 'unknown', { related: true });
		expect(store.path.map((transition) => transition.state)).not.toContain('s20');
		expect(store.path).toHaveLength(11);
	});

	it('keeps the messages of the few dozen states opened last, and forgets all when asked, also one on its way', async () => {
		const reading = deferred<Awaited<ReturnType<TraceApi['getTraceState']>>>();
		const value = { state: 's', transition: failedOrder().transitions[0]!, message: message() };
		const getTraceState = vi.fn(async (_id: string, _trace: string, state: string) => (state === 'slow' ? reading.promise : { ...value, state }));
		const store = new TraceStore('orders', { api: api({ getTraceState }), eventSource: fakeEventSources().open, mostStates: 3 });
		for (const state of ['a', 'b', 'c']) await store.loadState('t', state);
		// Opening a again makes it the newest: d lets b go, not a.
		await store.loadState('t', 'a');
		await store.loadState('t', 'd');
		expect(store.keptStates).toBe(3);
		expect(store.stateOf('t', 'b')).toBeUndefined();
		expect(store.stateOf('t', 'a')?.value?.state).toBe('a');

		const slow = store.loadState('t', 'slow');
		store.forgetStates();
		expect(store.keptStates).toBe(0);
		reading.resolve({ ...value, state: 'slow' });
		await slow;
		// The answer that arrived after the forget is not kept.
		expect(store.stateOf('t', 'slow')).toBeUndefined();
	});

	it('shows an expired execution and a search that did not finish as states, with a retry for the search', async () => {
		const getTrace = vi
			.fn()
			.mockRejectedValueOnce(new ApiError({ title: 'Gone', status: 410, code: 'expired' }))
			.mockRejectedValueOnce(new ApiError({ title: 'Slow', status: 503, code: 'trace-timeout' }))
			.mockResolvedValueOnce(failedOrder());
		const store = new TraceStore('orders', { api: api({ getTrace }), eventSource: fakeEventSources().open });
		store.select('a');
		await vi.waitFor(() => expect(store.selectedProblem?.kind).toBe('expired'));
		store.select('b');
		await vi.waitFor(() => expect(store.selectedProblem?.kind).toBe('searching'));
		expect(store.selectedProblem?.retry).toBe(true);
		store.retrySelected();
		await vi.waitFor(() => expect(store.selected?.id).toBe('trace-failed'));
		expect(store.selectedProblem).toBeUndefined();
	});

	it('reads a message once, with its parent; a problem is kept until asked again', async () => {
		const getTraceState = vi
			.fn()
			.mockRejectedValueOnce(new ApiError({ title: 'Forbidden', status: 403, code: 'forbidden', detail: 'needs access to payloads' }))
			.mockResolvedValue({ state: 's10', transition: failedOrder().transitions[9]!, message: message() });
		const store = new TraceStore('orders', { api: api({ getTraceState }), eventSource: fakeEventSources().open });
		await store.loadState('a', 's10');
		expect(getTraceState).toHaveBeenCalledWith('orders', 'a', 's10', { parent: true });
		expect(store.stateOf('a', 's10')?.problem?.kind).toBe('no-access');
		await store.loadState('a', 's10');
		expect(getTraceState).toHaveBeenCalledTimes(1);
		await store.loadState('a', 's10', true);
		expect(store.stateOf('a', 's10')?.value?.state).toBe('s10');
		await store.loadState('a', 's10');
		expect(getTraceState).toHaveBeenCalledTimes(2);
	});

	it('stops following on stop and close', async () => {
		const streams = fakeEventSources();
		const store = new TraceStore('orders', { api: api(), eventSource: streams.open });
		store.start();
		store.stop();
		expect(store.live).toBe('off');
		expect(streams.latest.readyState).toBe(2);
		store.close();
		store.start();
		expect(streams.sources).toHaveLength(1);
	});
});
