// Stand-ins shared by the unit tests. Not part of the app.

import type { IntegrationSummary } from './api/types.ts';
import type { FleetEventSource } from './stores/fleet.svelte.ts';

/** A summary that is valid by the contract, with the given fields changed. */
export function summaryOf(
	id: string,
	changes: Partial<IntegrationSummary> = {}
): IntegrationSummary {
	return {
		id,
		name: id,
		desiredState: 'running',
		state: 'running',
		version: 1,
		latestVersion: 1,
		hasDraft: false,
		replicas: { desired: 1, ready: 1, wanted: 1 },
		scaling: {
			class: 'scalable',
			minReplicas: 1,
			maxReplicas: 5,
			autoscale: { enabled: false, targetInFlight: 10, cooldownSeconds: 60 }
		},
		counters: { processed: 0, failed: 0, inFlight: 0 },
		updatedAt: '2026-12-05T12:00:00Z',
		...changes
	};
}

/** An EventSource a test drives by hand. */
export class FakeEventSource implements FleetEventSource {
	static readonly CONNECTING = 0;
	static readonly OPEN = 1;
	static readonly CLOSED = 2;

	readyState = FakeEventSource.CONNECTING;
	readonly url: string;
	readonly #listeners = new Map<string, ((event: MessageEvent) => void)[]>();

	constructor(url: string) {
		this.url = url;
	}

	addEventListener(type: string, listener: (event: MessageEvent) => void): void {
		this.#listeners.set(type, [...(this.#listeners.get(type) ?? []), listener]);
	}

	close(): void {
		this.readyState = FakeEventSource.CLOSED;
	}

	/** Delivers an event with `data` as its JSON, as the server would. */
	emit(type: string, data: unknown): void {
		this.emitRaw(type, JSON.stringify(data));
	}

	emitRaw(type: string, data: string): void {
		this.readyState = FakeEventSource.OPEN;
		for (const listener of this.#listeners.get(type) ?? []) {
			listener({ data } as MessageEvent);
		}
	}

	/**
	 * The connection fails. A browser then either retries by itself
	 * (CONNECTING) or, on an answer that is not a stream, gives up (CLOSED).
	 */
	fail(gaveUp = false): void {
		this.readyState = gaveUp ? FakeEventSource.CLOSED : FakeEventSource.CONNECTING;
		for (const listener of this.#listeners.get('error') ?? []) listener({} as MessageEvent);
	}
}

/** Makes FakeEventSources and remembers them, newest last. */
export function fakeEventSources() {
	const sources: FakeEventSource[] = [];
	return {
		sources,
		open: (url: string) => {
			const source = new FakeEventSource(url);
			sources.push(source);
			return source;
		},
		get latest(): FakeEventSource {
			const source = sources[sources.length - 1];
			if (!source) throw new Error('no stream was opened');
			return source;
		}
	};
}

/** A promise a test settles by hand. */
export function deferred<T>() {
	let resolve!: (value: T) => void;
	let reject!: (reason: unknown) => void;
	const promise = new Promise<T>((res, rej) => {
		resolve = res;
		reject = rej;
	});
	return { promise, resolve, reject };
}
