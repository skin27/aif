import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client.ts';
import type { FleetDelta, FleetSnapshot, IntegrationSummary } from '../api/types.ts';
import { deferred, fakeEventSources, summaryOf } from '../testing.ts';
import { FleetStore } from './fleet.svelte.ts';

const AT = '2026-12-05T12:00:00Z';

function snapshot(...integrations: IntegrationSummary[]): FleetSnapshot {
	return { at: AT, integrations };
}

function delta(changed: IntegrationSummary[], removed: string[] = []): FleetDelta {
	return { at: AT, changed, removed };
}

function ids(store: FleetStore): string[] {
	return store.integrations.map((summary) => summary.id);
}

function setup(options: ConstructorParameters<typeof FleetStore>[0] = {}) {
	const streams = fakeEventSources();
	let clock = new Date('2026-12-05T12:00:00Z');
	const store = new FleetStore({
		eventSource: streams.open,
		now: () => clock,
		...options
	});
	return {
		store,
		streams,
		setClock: (iso: string) => (clock = new Date(iso))
	};
}

beforeEach(() => {
	vi.useFakeTimers();
});

afterEach(() => {
	vi.useRealTimers();
});

describe('the stream', () => {
	it('is not opened before connect, and once by connect', () => {
		const { store, streams } = setup();
		expect(streams.sources).toHaveLength(0);

		store.connect();
		store.connect();

		expect(streams.sources).toHaveLength(1);
		expect(streams.latest.url).toBe('/api/events');
		expect(store.connection).toBe('connecting');
		expect(store.loaded).toBe(false);
		expect(store.lastHeardAt).toBeUndefined();
		expect(store.integrations).toEqual([]);
	});

	it('is live once the snapshot has arrived', () => {
		const { store, streams } = setup();
		store.connect();

		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('orders')));

		expect(store.connection).toBe('live');
		expect(store.loaded).toBe(true);
		expect(store.lastHeardAt).toEqual(new Date('2026-12-05T12:00:00Z'));
	});

	it('knows an empty fleet from a fleet it has not heard of yet', () => {
		const { store, streams } = setup();
		store.connect();
		expect(store.loaded).toBe(false);

		streams.latest.emit('fleet.snapshot', snapshot());

		expect(store.loaded).toBe(true);
		expect(store.integrations).toEqual([]);
	});

	it('is closed by disconnect, which also gives up a planned retry', () => {
		const { store, streams } = setup();
		store.connect();
		const first = streams.latest;
		first.fail(true);

		store.disconnect();
		vi.advanceTimersByTime(60_000);

		expect(first.readyState).toBe(2);
		expect(streams.sources).toHaveLength(1);
	});
});

describe('fleet.snapshot', () => {
	it('replaces everything', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a'), summaryOf('b')));

		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('b', { version: 2 }), summaryOf('c')));

		expect(ids(store)).toEqual(['b', 'c']);
		expect(store.get('b')?.version).toBe(2);
		expect(store.get('a')).toBeUndefined();
	});

	it('is sorted by name, then by id', () => {
		const { store, streams } = setup();
		store.connect();

		streams.latest.emit(
			'fleet.snapshot',
			snapshot(
				summaryOf('z', { name: 'alpha 10' }),
				summaryOf('y', { name: 'Beta' }),
				summaryOf('x', { name: 'alpha 2' }),
				summaryOf('w', { name: 'beta' })
			)
		);

		expect(ids(store)).toEqual(['x', 'z', 'w', 'y']);
	});

	it('is ignored when it is not a snapshot', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		streams.latest.emitRaw('fleet.snapshot', 'not json');
		streams.latest.emit('fleet.snapshot', { at: AT });
		streams.latest.emitRaw('fleet.snapshot', 'null');

		expect(ids(store)).toEqual(['a']);
	});
});

describe('fleet.delta', () => {
	it('adds, replaces and removes', () => {
		const { store, streams, setClock } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a'), summaryOf('b'), summaryOf('c')));
		const untouched = store.get('c');

		setClock('2026-12-05T12:00:05Z');
		streams.latest.emit(
			'fleet.delta',
			delta(
				[
					summaryOf('b', { state: 'degraded', reason: 'source failed' }),
					summaryOf('d', { name: 'aa' })
				],
				['a']
			)
		);

		expect(ids(store)).toEqual(['d', 'b', 'c']);
		expect(store.get('b')).toMatchObject({ state: 'degraded', reason: 'source failed' });
		// A summary the delta does not name is the very same object: its tile is left alone.
		expect(store.get('c')).toBe(untouched);
		expect(store.lastHeardAt).toEqual(new Date('2026-12-05T12:00:05Z'));
	});

	it('replaces a whole summary: a field the new one lacks is gone', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit(
			'fleet.snapshot',
			snapshot(summaryOf('a', { state: 'failed', reason: 'exited with status 1' }))
		);

		streams.latest.emit('fleet.delta', delta([summaryOf('a', { state: 'running' })]));

		expect(store.get('a')?.reason).toBeUndefined();
	});

	it('ignores the removal of an id it does not have', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		streams.latest.emit('fleet.delta', delta([], ['ghost']));

		expect(ids(store)).toEqual(['a']);
	});

	it('means nothing before the snapshot of its connection', () => {
		const { store, streams } = setup();
		store.connect();

		streams.latest.emit('fleet.delta', delta([summaryOf('a')]));

		expect(store.integrations).toEqual([]);
		expect(store.connection).toBe('connecting');
		expect(store.loaded).toBe(false);
	});
});

describe('a stream that fails', () => {
	it('keeps the tiles as the last known state', () => {
		const { store, streams, setClock } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a'), summaryOf('b')));

		setClock('2026-12-05T12:03:00Z');
		streams.latest.fail();

		expect(store.connection).toBe('reconnecting');
		expect(ids(store)).toEqual(['a', 'b']);
		expect(store.loaded).toBe(true);
		expect(store.lastHeardAt).toEqual(new Date('2026-12-05T12:00:00Z'));
	});

	it('knows when the live stream was lost, and forgets it with the next snapshot', () => {
		const { store, streams, setClock } = setup({ retry: { first: 1000, longest: 1000 } });
		store.connect();
		expect(store.lostAt).toBeUndefined();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		// A quiet fleet: nothing for minutes, then the stream drops.
		setClock('2026-12-05T12:07:00Z');
		streams.latest.fail(true);
		expect(store.lostAt).toEqual(new Date('2026-12-05T12:07:00Z'));

		// Attempts that fail later do not move it.
		setClock('2026-12-05T12:08:00Z');
		vi.advanceTimersByTime(1000);
		streams.latest.fail(true);
		expect(store.lostAt).toEqual(new Date('2026-12-05T12:07:00Z'));

		vi.advanceTimersByTime(1000);
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));
		expect(store.connection).toBe('live');
		expect(store.lostAt).toBeUndefined();
	});

	it('is reconnecting, not connecting, when the first attempt fails', () => {
		const { store, streams } = setup();
		store.connect();

		streams.latest.fail();

		expect(store.connection).toBe('reconnecting');
		expect(store.loaded).toBe(false);
		expect(store.lostAt).toBeUndefined();
	});

	it('leaves the retry to the browser while the browser retries', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		streams.latest.fail();
		vi.advanceTimersByTime(30_000);
		// The browser got through: a new snapshot on the same source.
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));
		vi.advanceTimersByTime(30_000);

		expect(streams.sources).toHaveLength(1);
		expect(store.connection).toBe('live');
	});

	it('starts over when a reconnect of the browser hangs for 40 seconds', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));
		vi.advanceTimersByTime(10_000);

		// The browser retries by itself (CONNECTING), and that never ends.
		streams.latest.fail();
		vi.advanceTimersByTime(29_999);
		expect(streams.sources).toHaveLength(1);
		vi.advanceTimersByTime(1);
		expect(streams.sources[0]?.readyState).toBe(2);

		vi.advanceTimersByTime(1000);
		expect(streams.sources).toHaveLength(2);
		expect(store.connection).toBe('reconnecting');
	});

	it('replaces what it had with the snapshot after the reconnect', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a'), summaryOf('b')));
		streams.latest.fail();

		// Nothing is replayed: `a` went away while the stream was down.
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('b', { version: 3 }), summaryOf('c')));

		expect(store.connection).toBe('live');
		expect(ids(store)).toEqual(['b', 'c']);
		expect(store.get('b')?.version).toBe(3);
	});

	it('does not trust a delta between the failure and the new snapshot', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));
		streams.latest.fail();

		streams.latest.emit('fleet.delta', delta([summaryOf('b')]));

		expect(ids(store)).toEqual(['a']);
		expect(store.connection).toBe('reconnecting');
	});

	it('opens a new stream itself when the browser gave up, waiting longer each time', () => {
		const { store, streams } = setup({ retry: { first: 1000, longest: 4000 } });
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		streams.latest.fail(true);
		expect(store.connection).toBe('reconnecting');
		vi.advanceTimersByTime(999);
		expect(streams.sources).toHaveLength(1);
		vi.advanceTimersByTime(1);
		expect(streams.sources).toHaveLength(2);

		streams.latest.fail(true);
		vi.advanceTimersByTime(1999);
		expect(streams.sources).toHaveLength(2);
		vi.advanceTimersByTime(1);
		expect(streams.sources).toHaveLength(3);

		streams.latest.fail(true);
		vi.advanceTimersByTime(4000);
		expect(streams.sources).toHaveLength(4);

		// The longest wait is the limit.
		streams.latest.fail(true);
		vi.advanceTimersByTime(4000);
		expect(streams.sources).toHaveLength(5);
	});

	it('starts with the short wait again after a snapshot', () => {
		const { store, streams } = setup({ retry: { first: 1000, longest: 8000 } });
		store.connect();
		streams.latest.fail(true);
		vi.advanceTimersByTime(1000);
		streams.latest.fail(true);
		vi.advanceTimersByTime(2000);
		expect(streams.sources).toHaveLength(3);

		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));
		streams.latest.fail(true);
		vi.advanceTimersByTime(1000);

		expect(streams.sources).toHaveLength(4);
	});

	it('ignores a stream it has replaced', () => {
		const { store, streams } = setup();
		store.connect();
		const old = streams.latest;
		old.emit('fleet.snapshot', snapshot(summaryOf('a')));
		old.fail(true);
		vi.advanceTimersByTime(1000);
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('b')));

		old.emit('fleet.snapshot', snapshot(summaryOf('stale')));
		old.emit('fleet.delta', delta([summaryOf('stale')]));
		old.fail();

		expect(ids(store)).toEqual(['b']);
		expect(store.connection).toBe('live');
	});
});

describe('a stream that goes silent', () => {
	it('is alive while pings arrive, whatever else does not', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		for (let n = 0; n < 6; n++) {
			vi.advanceTimersByTime(15_000);
			streams.latest.emit('ping', { at: AT });
		}

		expect(streams.sources).toHaveLength(1);
		expect(streams.latest.readyState).not.toBe(2);
		expect(store.connection).toBe('live');
	});

	it('takes a ping as a sign of life: lastHeardAt moves', () => {
		const { store, streams, setClock } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		setClock('2026-12-05T12:00:15Z');
		streams.latest.emit('ping', { at: AT });

		expect(store.lastHeardAt).toEqual(new Date('2026-12-05T12:00:15Z'));
	});

	it('is dead after 40 seconds without any event: closed, and opened again as after a drop', () => {
		const { store, streams, setClock } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));
		const first = streams.latest;

		setClock('2026-12-05T12:00:39Z');
		vi.advanceTimersByTime(39_999);
		expect(first.readyState).not.toBe(2);
		expect(store.connection).toBe('live');

		setClock('2026-12-05T12:00:40Z');
		vi.advanceTimersByTime(1);
		expect(first.readyState).toBe(2);
		expect(store.connection).toBe('reconnecting');
		expect(store.lostAt).toEqual(new Date('2026-12-05T12:00:40Z'));
		// The tiles stay as they were: the last known state.
		expect(ids(store)).toEqual(['a']);

		// After the first retry delay, a new stream.
		vi.advanceTimersByTime(1000);
		expect(streams.sources).toHaveLength(2);
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('b')));
		expect(store.connection).toBe('live');
		expect(ids(store)).toEqual(['b']);
	});

	it('counts any event: a delta keeps it alive as a ping does', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		vi.advanceTimersByTime(30_000);
		streams.latest.emit('fleet.delta', delta([summaryOf('a', { version: 2 })]));
		vi.advanceTimersByTime(30_000);

		expect(streams.sources).toHaveLength(1);
		expect(store.connection).toBe('live');
	});

	it('is dead when a new connection brings no snapshot within 40 seconds', () => {
		const { store, streams } = setup();
		store.connect();

		vi.advanceTimersByTime(40_000);
		expect(streams.latest.readyState).toBe(2);
		vi.advanceTimersByTime(1000);

		expect(streams.sources).toHaveLength(2);
		expect(store.connection).toBe('reconnecting');
	});

	it('ignores a ping of a stream it replaced', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));
		const old = streams.latest;
		vi.advanceTimersByTime(41_000);
		expect(streams.sources).toHaveLength(2);

		old.emit('ping', { at: AT });
		vi.advanceTimersByTime(39_000);

		// The new stream sent nothing for 39 s: still waiting, not reopened.
		expect(streams.sources).toHaveLength(2);
		expect(store.connection).toBe('reconnecting');
	});

	it('stops watching on disconnect', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		store.disconnect();
		vi.advanceTimersByTime(120_000);

		expect(streams.sources).toHaveLength(1);
	});
});

describe('Play and Stop', () => {
	function withApi() {
		const play = deferred<IntegrationSummary>();
		const stop = deferred<IntegrationSummary>();
		const api = {
			play: vi.fn(() => play.promise),
			stop: vi.fn(() => stop.promise)
		};
		const context = setup({ api, confirmWithin: 5000 });
		context.store.connect();
		return { ...context, api, play, stop };
	}

	const stopped = () => summaryOf('a', { desiredState: 'stopped', state: 'stopped' });

	it('is pending at once, and settles when the stream shows the new desired state', async () => {
		const { store, streams, api, play } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));

		const done = store.play('a');
		expect(store.pending('a')).toBe('play');
		expect(api.play).toHaveBeenCalledWith('a');

		// The answer of the call does not settle it: the stream does.
		play.resolve(summaryOf('a', { state: 'starting' }));
		await done;
		expect(store.pending('a')).toBe('play');

		// A delta that still shows the old desired state is not the confirmation.
		streams.latest.emit('fleet.delta', delta([stopped()]));
		expect(store.pending('a')).toBe('play');

		streams.latest.emit('fleet.delta', delta([summaryOf('a', { state: 'starting' })]));
		expect(store.pending('a')).toBeUndefined();
		expect(store.problem('a')).toBeUndefined();
	});

	it('settles when the stream confirms before the call answers', async () => {
		const { store, streams, stop } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));

		const done = store.stop('a');
		expect(store.pending('a')).toBe('stop');
		streams.latest.emit(
			'fleet.delta',
			delta([summaryOf('a', { desiredState: 'stopped', state: 'stopping' })])
		);
		expect(store.pending('a')).toBeUndefined();

		stop.resolve(summaryOf('a', { desiredState: 'stopped', state: 'stopping' }));
		await done;
		vi.advanceTimersByTime(60_000);

		expect(store.pending('a')).toBeUndefined();
		expect(store.problem('a')).toBeUndefined();
	});

	it('puts the button back and keeps the problem when the call fails', async () => {
		const { store, streams, play } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));

		const done = store.play('a');
		play.reject(
			new ApiError({ title: 'Runtime unavailable', status: 503, detail: 'dif is not installed' })
		);
		await done;

		expect(store.pending('a')).toBeUndefined();
		expect(store.problem('a')).toEqual({
			command: 'play',
			title: 'Runtime unavailable',
			detail: 'dif is not installed'
		});
		// The tile is what the stream says it is.
		expect(store.get('a')?.desiredState).toBe('stopped');
	});

	it('forgets the problem when it is dismissed or the command is given again', async () => {
		const { store, streams, api, play } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));
		const failed = store.play('a');
		play.reject(new ApiError({ title: 'No', status: 500 }));
		await failed;

		store.dismissProblem('a');
		expect(store.problem('a')).toBeUndefined();

		api.play.mockImplementationOnce(() => Promise.reject(new ApiError({ title: 'No', status: 500 })));
		await store.play('a');
		expect(store.problem('a')).toBeDefined();

		api.play.mockImplementationOnce(() => new Promise(() => {}));
		void store.play('a');
		expect(store.problem('a')).toBeUndefined();
		expect(store.pending('a')).toBe('play');
	});

	it('does not send a second command while one is pending', () => {
		const { store, streams, api } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));

		void store.play('a');
		void store.play('a');
		void store.stop('a');

		expect(api.play).toHaveBeenCalledTimes(1);
		expect(api.stop).not.toHaveBeenCalled();
	});

	it('says so when a live stream never confirms an accepted command', async () => {
		const { store, streams, play } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));

		const done = store.play('a');
		play.resolve(summaryOf('a', { state: 'starting' }));
		await done;
		vi.advanceTimersByTime(4999);
		expect(store.pending('a')).toBe('play');
		vi.advanceTimersByTime(1);

		expect(store.pending('a')).toBeUndefined();
		expect(store.problem('a')).toMatchObject({ command: 'play', title: 'Not confirmed' });
	});

	it('waits for the next snapshot when the stream is down', async () => {
		const { store, streams, play } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));

		const done = store.play('a');
		play.resolve(summaryOf('a', { state: 'starting' }));
		await done;
		streams.latest.fail();
		vi.advanceTimersByTime(60_000);
		expect(store.pending('a')).toBe('play');
		expect(store.problem('a')).toBeUndefined();

		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a')));
		expect(store.pending('a')).toBeUndefined();
	});

	it('drops the pending command of an integration that is gone', () => {
		const { store, streams } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));
		void store.play('a');

		streams.latest.emit('fleet.delta', delta([], ['a']));

		expect(store.pending('a')).toBeUndefined();
	});

	it('only listens when it was given no api', async () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));

		await store.play('a');

		expect(store.pending('a')).toBeUndefined();
	});
});

describe('scale', () => {
	function withApi() {
		const answers: ReturnType<typeof deferred<IntegrationSummary | undefined>>[] = [];
		const api = {
			play: vi.fn(async () => undefined),
			stop: vi.fn(async () => undefined),
			scale: vi.fn(() => {
				const answer = deferred<IntegrationSummary | undefined>();
				answers.push(answer);
				return answer.promise;
			})
		};
		const context = setup({ api, confirmWithin: 5000 });
		context.store.connect();
		return { ...context, api, answers };
	}

	const running = (desired: number, ready = desired) => summaryOf('a', { replicas: { desired, ready } });
	const stopped = () => summaryOf('a', { desiredState: 'stopped', state: 'stopped', replicas: { desired: 0, ready: 0 } });

	it('shows the number asked for at once, and lets it go when the stream shows it', async () => {
		const { store, streams, api, answers } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(running(1)));
		expect(store.wanted('a')).toBe(1);

		const done = store.scale('a', 3);
		expect(store.scaleTarget('a')).toBe(3);
		expect(api.scale).toHaveBeenCalledWith('a', { replicas: 3 });

		answers[0]!.resolve(running(3, 1));
		await done;
		// The answer is not the confirmation; a delta that still shows 1 is not either.
		streams.latest.emit('fleet.delta', delta([running(1)]));
		expect(store.scaleTarget('a')).toBe(3);

		streams.latest.emit('fleet.delta', delta([running(3, 1)]));
		expect(store.scaleTarget('a')).toBeUndefined();
		expect(store.wanted('a')).toBe(3);
		expect(store.scaleProblem('a')).toBeUndefined();
	});

	it('sends only the last of quick presses once the first is answered', async () => {
		const { store, streams, api, answers } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(running(1)));

		const first = store.scale('a', 2);
		void store.scale('a', 3);
		void store.scale('a', 4);
		expect(store.scaleTarget('a')).toBe(4);
		expect(api.scale).toHaveBeenCalledTimes(1);

		answers[0]!.resolve(undefined);
		await vi.waitFor(() => expect(api.scale).toHaveBeenCalledTimes(2));
		expect(api.scale).toHaveBeenLastCalledWith('a', { replicas: 4 });
		answers[1]!.resolve(undefined);
		await first;

		// The stream showed 2 meanwhile: not the number asked for last.
		streams.latest.emit('fleet.delta', delta([running(2)]));
		expect(store.scaleTarget('a')).toBe(4);
		streams.latest.emit('fleet.delta', delta([running(4)]));
		expect(store.scaleTarget('a')).toBeUndefined();
	});

	it('keeps a refusal with its code and detail, and puts the number back', async () => {
		const { store, streams, answers } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(running(1)));

		const done = store.scale('a', 2);
		answers[0]!.reject(
			new ApiError({ title: 'Conflict', status: 409, code: 'singleton', detail: 'a runs one instance only: flow main, source tick (timer).' })
		);
		await done;

		expect(store.scaleTarget('a')).toBeUndefined();
		expect(store.wanted('a')).toBe(1);
		expect(store.scaleProblem('a')).toMatchObject({ status: 409, code: 'singleton', detail: expect.stringContaining('tick (timer)') });

		// A new try takes the problem away; it can also be dismissed.
		void store.scale('a', 2);
		expect(store.scaleProblem('a')).toBeUndefined();
		answers[1]!.reject(new ApiError({ title: 'Bad Request', status: 400, code: 'out-of-bounds' }));
		await vi.waitFor(() => expect(store.scaleProblem('a')?.code).toBe('out-of-bounds'));
		store.dismissScaleProblem('a');
		expect(store.scaleProblem('a')).toBeUndefined();
	});

	it('remembers the number of a stopped integration: the last seen running, or asked for since', async () => {
		const { store, streams, answers } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(running(2)));
		streams.latest.emit('fleet.delta', delta([stopped()]));
		expect(store.get('a')?.replicas.desired).toBe(0);
		expect(store.wanted('a')).toBe(2);

		const done = store.scale('a', 4);
		answers[0]!.resolve(stopped());
		await done;
		// Stopped, the summary says 0: the answer is all there is to confirm it.
		expect(store.scaleTarget('a')).toBeUndefined();
		expect(store.wanted('a')).toBe(4);

		// A new snapshot keeps it for an integration still there, not for one gone.
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));
		expect(store.wanted('a')).toBe(4);
		streams.latest.emit('fleet.snapshot', snapshot());
		expect(store.wanted('a')).toBeUndefined();
	});

	it('does not know the number of a stopped integration it never saw running', () => {
		const { store, streams } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(stopped()));
		expect(store.wanted('a')).toBeUndefined();
	});

	it('gives up a target the stream never shows, once confirmWithin is over', async () => {
		const { store, streams, answers } = withApi();
		streams.latest.emit('fleet.snapshot', snapshot(running(1)));
		const done = store.scale('a', 2);
		answers[0]!.resolve(undefined);
		await done;

		vi.advanceTimersByTime(5000);
		expect(store.scaleTarget('a')).toBeUndefined();
		expect(store.wanted('a')).toBe(1);
	});
});

describe('rollouts', () => {
	const progressing = { fromVersion: 1, toVersion: 2, phase: 'progressing' as const, startedAt: AT };

	it('are the summary’s while it carries one', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a', { version: 2, rollout: progressing })));
		expect(store.rollout('a')).toEqual(progressing);
	});

	it('are remembered as complete when a progressing one leaves the summary, ended when the delta says', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a', { version: 2, rollout: progressing })));

		streams.latest.emit('fleet.delta', { at: '2026-12-05T12:01:00Z', changed: [summaryOf('a', { version: 2 })], removed: [] });
		expect(store.rollout('a')).toEqual({ ...progressing, phase: 'complete', endedAt: '2026-12-05T12:01:00Z' });

		// One that went back stays as the summary says; another deploy while stopped forgets it.
		const reverted = { ...progressing, phase: 'reverted' as const, reason: 'not ready', endedAt: AT };
		streams.latest.emit('fleet.delta', delta([summaryOf('a', { version: 1, rollout: reverted })]));
		expect(store.rollout('a')).toEqual(reverted);
		streams.latest.emit('fleet.delta', delta([summaryOf('a', { version: 2 })]));
		expect(store.rollout('a')).toBeUndefined();
	});

	it('are forgotten with their integration', () => {
		const { store, streams } = setup();
		store.connect();
		streams.latest.emit('fleet.snapshot', snapshot(summaryOf('a', { version: 2, rollout: progressing })));
		streams.latest.emit('fleet.delta', delta([], ['a']));
		expect(store.rollout('a')).toBeUndefined();
	});

	it('ask nothing of a Factory of slice 3, whose summaries have no scaling and no rollout', () => {
		const { store, streams } = setup();
		store.connect();
		const old = summaryOf('a') as Partial<IntegrationSummary>;
		delete old.scaling;
		streams.latest.emit('fleet.snapshot', snapshot(old as IntegrationSummary));
		expect(store.rollout('a')).toBeUndefined();
		expect(store.wanted('a')).toBe(1);
	});
});
