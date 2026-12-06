import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client.ts';
import type { ChangeRequest } from '../api/types.ts';
import { fakeEventSources, summaryOf } from '../testing.ts';
import { ChangesStore, type ChangesApi } from './changes.svelte.ts';
import { FleetStore } from './fleet.svelte.ts';

const AT = '2026-12-06T10:00:00Z';

function changeOf(id: string, changes: Partial<ChangeRequest> = {}): ChangeRequest {
	return {
		id,
		integration: 'orders',
		kind: 'deploy',
		version: 2,
		status: 'pending',
		title: `Deploy orders v2 (${id})`,
		payloadHash: `hash-${id}`,
		review: { state: 'running', fromVersion: 1, toVersion: 2, capabilities: [], capabilitiesAdded: [] },
		createdAt: AT,
		requestedBy: { kind: 'assistant', user: { id: 'local', name: 'local' } },
		...changes
	};
}

function api(overrides: Partial<ChangesApi> = {}): ChangesApi {
	return {
		listChangeRequests: vi.fn(async () => ({ changes: [] })),
		getChangeRequest: vi.fn(async (id: string) => changeOf(id)),
		approveChangeRequest: vi.fn(async (id: string) => changeOf(id, { status: 'executed', decidedAt: AT, outcome: 'Deployed v2.' })),
		rejectChangeRequest: vi.fn(async (id: string) => changeOf(id, { status: 'rejected', decidedAt: AT })),
		...overrides
	};
}

describe('the change requests', () => {
	it('loads the pending ones, newest first', async () => {
		const store = new ChangesStore(
			api({
				listChangeRequests: vi.fn(async () => ({
					changes: [changeOf('old', { createdAt: '2026-12-06T09:00:00Z' }), changeOf('new', { createdAt: '2026-12-06T11:00:00Z' })]
				}))
			})
		);
		await store.load();

		expect(store.loaded).toBe(true);
		expect(store.pending.map((change) => change.id)).toEqual(['new', 'old']);
	});

	it('a decided one never goes back to pending', () => {
		const store = new ChangesStore(api());
		store.take(changeOf('c1', { status: 'executed', decidedAt: AT }));
		store.take(changeOf('c1'));

		expect(store.get('c1')?.status).toBe('executed');
		expect(store.pending).toEqual([]);
		expect(store.decided.map((change) => change.id)).toEqual(['c1']);
	});

	it('approve sends the hash the card rendered, not what the store holds by then, and takes the answer', async () => {
		const calls = api();
		const store = new ChangesStore(calls);
		store.take(changeOf('c1', { payloadHash: 'newer' }));
		await store.approve('c1', 'hash-c1');

		expect(calls.approveChangeRequest).toHaveBeenCalledWith('c1', { payloadHash: 'hash-c1' });
		expect(store.get('c1')).toMatchObject({ status: 'executed', outcome: 'Deployed v2.' });
		expect(store.busy('c1')).toBeUndefined();
	});

	it('reject sends the reason when there is one', async () => {
		const calls = api();
		const store = new ChangesStore(calls);
		store.take(changeOf('c1'));
		store.take(changeOf('c2'));
		await store.reject('c1', '  not now  ');
		await store.reject('c2', '   ');

		expect(calls.rejectChangeRequest).toHaveBeenNthCalledWith(1, 'c1', { reason: 'not now' });
		expect(calls.rejectChangeRequest).toHaveBeenNthCalledWith(2, 'c2', {});
		expect(store.get('c1')?.status).toBe('rejected');
	});

	it('a 409 on approve says why, and shows the change request as it is now', async () => {
		const calls = api({
			approveChangeRequest: vi.fn(async () => {
				throw new ApiError({ status: 409, title: 'The change request is stale', detail: 'orders moved on.' });
			}),
			getChangeRequest: vi.fn(async (id: string) => changeOf(id, { status: 'stale', decidedAt: AT, outcome: 'orders moved on.' }))
		});
		const store = new ChangesStore(calls);
		store.take(changeOf('c1'));
		await store.approve('c1', 'hash-c1');

		expect(store.problem('c1')).toEqual({ decision: 'approve', status: 409, title: 'The change request is stale', detail: 'orders moved on.' });
		expect(store.get('c1')?.status).toBe('stale');
	});

	it('a copy without the diff (the list, an event) never takes away a diff on screen', async () => {
		const diff = { from: '1', to: '2', lines: [{ op: 'add' as const, text: 'x', newLine: 1 }], added: 1, removed: 0 };
		const withDiff = changeOf('c1', { review: { ...changeOf('c1').review, diff } });
		const calls = api({ getChangeRequest: vi.fn(async () => withDiff) });
		const store = new ChangesStore(calls);
		store.take(changeOf('c1'));
		// Not read whole yet: no diff does not mean there is none.
		expect(store.whole('c1')).toBe(false);

		await store.fetch('c1');
		expect(store.get('c1')?.review.diff).toEqual(diff);
		store.take(changeOf('c1', { status: 'executed', decidedAt: AT }));
		expect(store.get('c1')?.review.diff).toEqual(diff);
		expect(store.get('c1')?.status).toBe('executed');

		// Read whole without a diff: there is none.
		const plain = new ChangesStore(api());
		await plain.fetch('c2');
		expect(plain.whole('c2')).toBe(true);
		expect(plain.get('c2')?.review.diff).toBeUndefined();
	});

	it('tells its listeners when one is decided, once', () => {
		const store = new ChangesStore(api());
		const decided = vi.fn();
		store.onDecided(decided);
		store.take(changeOf('c1'));
		store.take(changeOf('c1', { status: 'rejected', decidedAt: AT }));
		store.take(changeOf('c1', { status: 'rejected', decidedAt: AT }));

		expect(decided).toHaveBeenCalledTimes(1);
	});
});

describe('the fleet stream', () => {
	it('keeps two pages current: a decision made in one shows in the other', async () => {
		const pages = [0, 1].map(() => {
			const sources = fakeEventSources();
			const fleet = new FleetStore({ eventSource: sources.open });
			const changes = new ChangesStore(api());
			changes.connect(fleet);
			fleet.connect();
			return { sources, fleet, changes };
		});
		const [first, second] = pages as [(typeof pages)[0], (typeof pages)[0]];
		for (const page of pages) page.sources.latest.emit('fleet.snapshot', { at: AT, integrations: [summaryOf('orders')] });

		// Proposed: every page hears of it.
		for (const page of pages) page.sources.latest.emit('change.updated', changeOf('c1'));
		expect(first.changes.pending.map((change) => change.id)).toEqual(['c1']);
		expect(second.changes.pending.map((change) => change.id)).toEqual(['c1']);

		// Approved in the first page: its answer, then the event to everyone.
		await first.changes.approve('c1', 'hash-c1');
		expect(first.changes.get('c1')?.status).toBe('executed');
		expect(second.changes.get('c1')?.status).toBe('pending');
		const decided = changeOf('c1', { status: 'executed', decidedAt: AT, outcome: 'Deployed v2.' });
		for (const page of pages) page.sources.latest.emit('change.updated', decided);

		expect(second.changes.get('c1')).toMatchObject({ status: 'executed', outcome: 'Deployed v2.' });
		expect(second.changes.pending).toEqual([]);
		for (const page of pages) page.fleet.disconnect();
	});

	it('reads the pending list again after a reconnect, and asks about one decided meanwhile', async () => {
		const sources = fakeEventSources();
		const fleet = new FleetStore({ eventSource: sources.open, retry: { first: 1, longest: 1 } });
		const calls = api({
			listChangeRequests: vi.fn<ChangesApi['listChangeRequests']>().mockResolvedValueOnce({ changes: [changeOf('c1')] }).mockResolvedValue({ changes: [] }),
			getChangeRequest: vi.fn(async (id: string) => changeOf(id, { status: 'rejected', decidedAt: AT }))
		});
		const changes = new ChangesStore(calls);
		changes.connect(fleet);
		fleet.connect();

		sources.latest.emit('fleet.snapshot', { at: AT, integrations: [] });
		await vi.waitFor(() => expect(changes.pending.map((change) => change.id)).toEqual(['c1']));

		sources.latest.fail(true);
		await vi.waitFor(() => expect(sources.sources).toHaveLength(2));
		sources.latest.emit('fleet.snapshot', { at: AT, integrations: [] });

		await vi.waitFor(() => expect(changes.get('c1')?.status).toBe('rejected'));
		expect(calls.listChangeRequests).toHaveBeenCalledTimes(2);
		expect(calls.getChangeRequest).toHaveBeenCalledWith('c1');
		fleet.disconnect();
	});

	it('an event of a stream that was replaced is ignored, and a subscription can stop', async () => {
		const sources = fakeEventSources();
		const fleet = new FleetStore({ eventSource: sources.open, retry: { first: 1, longest: 1 } });
		const seen: object[] = [];
		const stop = fleet.subscribe('change.updated', (data) => seen.push(data));
		fleet.connect();
		const first = sources.latest;
		first.emit('change.updated', { id: 'a' });

		// The first stream gives up; a second one is opened.
		first.fail(true);
		await vi.waitFor(() => expect(sources.sources).toHaveLength(2));
		const second = sources.latest;
		expect(second).not.toBe(first);
		first.emit('change.updated', { id: 'from the old stream' });
		second.emit('change.updated', { id: 'b' });
		expect(seen).toEqual([{ id: 'a' }, { id: 'b' }]);

		stop();
		second.emit('change.updated', { id: 'c' });
		expect(seen).toEqual([{ id: 'a' }, { id: 'b' }]);
		fleet.disconnect();
	});
});
