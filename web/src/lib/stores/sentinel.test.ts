import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client.ts';
import type { SentinelStatus } from '../api/types.ts';
import { deferred, fakeEventSources } from '../testing.ts';
import { FleetStore } from './fleet.svelte.ts';
import { SentinelStore, validateInterval } from './sentinel.svelte.ts';

const OFF: SentinelStatus = { enabled: false, intervalMinutes: 15, running: false };

function api(status: SentinelStatus = OFF) {
	return {
		getSentinel: vi.fn(async (): Promise<SentinelStatus> => status),
		setSentinel: vi.fn(
			async (body: { enabled: boolean; intervalMinutes: number }): Promise<SentinelStatus> => ({ ...status, ...body, nextRunAt: '2026-12-06T10:15:00Z' })
		),
		runSentinel: vi.fn(async (): Promise<SentinelStatus> => ({ ...status, running: true, lastRunAt: '2026-12-06T10:00:00Z' }))
	};
}

describe('the sentinel', () => {
	it('is read on load', async () => {
		const store = new SentinelStore(api());
		await store.load();
		expect(store.status).toEqual(OFF);
	});

	it('is kept current by sentinel.updated, and read again after every reconnect', async () => {
		const calls = api();
		const store = new SentinelStore(calls);
		const streams = fakeEventSources();
		const fleet = new FleetStore({ eventSource: streams.open });
		store.connect(fleet);
		fleet.connect();

		streams.latest.emit('fleet.snapshot', { at: '2026-12-06T10:00:00Z', integrations: [] });
		await vi.waitFor(() => expect(calls.getSentinel).toHaveBeenCalledOnce());

		const ended: SentinelStatus = {
			...OFF,
			lastRunAt: '2026-12-06T10:00:00Z',
			lastOutcome: { result: 'triaged', integrations: ['edi-inbound'], notes: 1, changes: ['c1'] },
			sessionId: 's9'
		};
		streams.latest.emit('sentinel.updated', { ...OFF, running: true });
		expect(store.status?.running).toBe(true);
		streams.latest.emit('sentinel.updated', ended);
		expect(store.status).toEqual(ended);
		// Something that is not a status changes nothing.
		streams.latest.emit('sentinel.updated', { hello: 'world' });
		expect(store.status).toEqual(ended);
		fleet.disconnect();
	});

	it('runs now: the answer says it runs', async () => {
		const calls = api();
		const store = new SentinelStore(calls);
		await store.run();
		expect(calls.runSentinel).toHaveBeenCalledOnce();
		expect(store.status).toMatchObject({ running: true });
		expect(store.starting).toBe(false);
	});

	it('says why it did not run: without credentials for the model, 503', async () => {
		const calls = api();
		calls.runSentinel.mockRejectedValueOnce(new ApiError({ title: 'Service Unavailable', status: 503, detail: 'no credentials for the model' }));
		const store = new SentinelStore(calls);
		await store.run();
		expect(store.actionProblem).toMatchObject({ status: 503, detail: 'no credentials for the model' });
		store.dismissProblem();
		expect(store.actionProblem).toBeUndefined();
	});

	it('saves its schedule, and answers a refusal (403 for a non-admin)', async () => {
		const calls = api();
		const store = new SentinelStore(calls);
		expect(await store.save(true, 30)).toBeUndefined();
		expect(calls.setSentinel).toHaveBeenCalledWith({ enabled: true, intervalMinutes: 30 });
		expect(store.status).toMatchObject({ enabled: true, intervalMinutes: 30, nextRunAt: expect.any(String) });

		calls.setSentinel.mockRejectedValueOnce(new ApiError({ title: 'Forbidden', status: 403, code: 'forbidden', detail: 'needs the role admin' }));
		expect(await store.save(false, 30)).toMatchObject({ status: 403 });
		expect(store.actionProblem?.detail).toBe('needs the role admin');
	});

	describe('an answer and an event that cross', () => {
		function wired() {
			const answer = deferred<SentinelStatus>();
			const calls = api();
			calls.runSentinel.mockImplementationOnce(() => answer.promise);
			calls.getSentinel.mockImplementation(() => answer.promise);
			const store = new SentinelStore(calls);
			const streams = fakeEventSources();
			const fleet = new FleetStore({ eventSource: streams.open });
			store.connect(fleet);
			fleet.connect();
			return { store, answer, streams, fleet };
		}
		const ENDED: SentinelStatus = { ...OFF, lastRunAt: '2026-12-06T10:00:00Z', lastOutcome: { result: 'idle', integrations: [], notes: 0, changes: [] } };
		const STARTED: SentinelStatus = { ...OFF, running: true, lastRunAt: '2026-12-06T10:00:00Z' };

		it('a run that ends before its 202 arrives: the end stays, Run now is offered again', async () => {
			const { store, answer, streams, fleet } = wired();
			const running = store.run();
			streams.latest.emit('sentinel.updated', STARTED);
			streams.latest.emit('sentinel.updated', ENDED);
			answer.resolve(STARTED);
			await running;
			expect(store.status).toEqual(ENDED);
			expect(store.starting).toBe(false);
			fleet.disconnect();
		});

		it('the 202 first, then the end: the end is taken', async () => {
			const { store, answer, streams, fleet } = wired();
			const running = store.run();
			answer.resolve(STARTED);
			await running;
			expect(store.status).toEqual(STARTED);
			streams.latest.emit('sentinel.updated', ENDED);
			expect(store.status).toEqual(ENDED);
			fleet.disconnect();
		});

		it('a read after a reconnect that answers after an event: the event stays', async () => {
			const { store, answer, streams, fleet } = wired();
			const reading = store.load();
			streams.latest.emit('sentinel.updated', ENDED);
			answer.resolve(STARTED);
			await reading;
			expect(store.status).toEqual(ENDED);
			fleet.disconnect();
		});
	});

	it('checks the interval as typed: 5 to 1440 minutes', () => {
		expect(validateInterval('15')).toEqual({ value: 15 });
		expect(validateInterval('4').error).toContain('5 to 1440');
		expect(validateInterval('1441').error).toBeDefined();
		expect(validateInterval('x').error).toBeDefined();
	});
});
