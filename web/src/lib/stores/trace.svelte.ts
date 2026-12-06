// TraceStore owns Trace mode of one integration: the execution list (newest
// first, filtered), its live tail, the execution that is selected with its
// transitions, and the messages read at its states (a cache, by trace and
// state). It is made by the scope of an integration, next to its other
// stores, so the list and the selection survive moving between its
// canvases.
//
// The list is `GET /traces`; the live tail is `/trace-events`, which sends
// only what ends after it opened. So the stream is opened first and the list
// read after it, and both are merged by id: nothing that ends in between is
// lost. A gap the stream tells of is kept in the list where it happened. A
// stream that dropped and opened again reads the list again for what it
// missed meanwhile. The stream filters by flow, step and status itself; the
// message id is matched here.
//
// What cannot be had is a state, not an error: an execution that expired or
// whose instance is gone, an instance that did not answer, a search that
// did not finish in time (try again).

import { SvelteMap } from 'svelte/reactivity';
import { ApiError, traceEventsUrl, type Api } from '../api/client.ts';
import type { Problem, Trace, TraceGap, TraceInstanceStatus, TraceState, TraceSummary } from '../api/types.ts';
import { backoff } from '../problem.ts';
import {
	appendGap,
	appendTrace,
	cleanFilter,
	mergeList,
	sameFilter,
	traceProblemOf,
	type TraceFilter,
	type TraceProblemState,
	type TraceRow
} from '../trace/list.ts';
import { pathTransitions } from '../trace/path.ts';

export type TraceApi = Pick<Api, 'listTraces' | 'getTrace' | 'getTraceState'>;

/** The part of `EventSource` the store uses, so that a test can stand in for it. */
export interface TraceEventSource {
	readonly readyState: number;
	addEventListener(type: string, listener: (event: MessageEvent) => void): void;
	close(): void;
}

/** `off`: not following; `connecting`, `live`, `reconnecting`: as the fleet's stream. */
export type LiveState = 'off' | 'connecting' | 'live' | 'reconnecting';

const CLOSED = 2;

export interface TraceStoreOptions {
	api: TraceApi;
	/** Makes the live stream; the browser's `EventSource` by default. */
	eventSource?: (url: string) => TraceEventSource;
	/** How many executions are asked for at once. */
	limit?: number;
	/** The first and the longest wait before a stream that gave up is opened again, in milliseconds. */
	retry?: { first: number; longest: number };
	now?: () => Date;
	/** How many messages read at states are kept, the newest first. */
	mostStates?: number;
}

/** A message read at a state: on its way, there, or why not. */
export interface StateEntry {
	loading: boolean;
	value?: TraceState;
	problem?: TraceProblemState;
}

function problemOf(error: unknown, title: string): Problem {
	return error instanceof ApiError ? error.problem : { title, status: 0, detail: String(error) };
}

function parse<T>(event: MessageEvent): T | undefined {
	try {
		const data: unknown = JSON.parse(String(event.data));
		return typeof data === 'object' && data !== null ? (data as T) : undefined;
	} catch {
		return undefined;
	}
}

function isSummary(value: object): value is TraceSummary {
	const trace = value as Partial<TraceSummary>;
	return typeof trace.id === 'string' && typeof trace.endedAt === 'string' && typeof trace.flow === 'string';
}

function isGap(value: object): value is TraceGap {
	const gap = value as Partial<TraceGap>;
	return typeof gap.instance === 'string' && (gap.reason === 'expired' || gap.reason === 'replaced' || gap.reason === 'behind');
}

const stateKey = (traceId: string, stateId: string) => `${traceId}\u0000${stateId}`;

export class TraceStore {
	readonly id: string;
	/** The filter as it was last applied. */
	filter = $state.raw<TraceFilter>({});
	/** The list: executions newest first, and the gaps the stream told of. */
	rows = $state.raw<TraceRow[]>([]);
	/** Per instance, whether it answered the last read of the list. */
	instances = $state.raw<TraceInstanceStatus[]>([]);
	/** False when an instance that should record did not answer the last read. */
	complete = $state(true);
	/** Whether the list was read at least once for the filter as it is. */
	loaded = $state(false);
	loading = $state(false);
	/** Why the list could not be read. */
	listProblem = $state.raw<TraceProblemState>();
	live = $state<LiveState>('off');

	/** The id of the execution that is selected. */
	selectedId = $state<string>();
	/** Its transitions, once read. */
	selected = $state.raw<Trace>();
	selectedLoading = $state(false);
	selectedProblem = $state.raw<TraceProblemState>();

	readonly #states = new SvelteMap<string, StateEntry>();
	readonly #api: TraceApi;
	readonly #open: (url: string) => TraceEventSource;
	readonly #limit: number;
	readonly #retry: { first: number; longest: number };
	readonly #now: () => Date;
	#source?: TraceEventSource;
	#started = false;
	#lostLive = false;
	#attempts = 0;
	#retryTimer?: ReturnType<typeof setTimeout>;
	#listGeneration = 0;
	#selectGeneration = 0;
	#gaps = 0;
	#closed = false;
	/** Raised whenever the messages read are forgotten: a read on its way then writes nothing. */
	#stateGeneration = 0;
	readonly #mostStates: number;

	/** The executions of the list, without its gaps. */
	readonly traces: TraceSummary[] = $derived(
		this.rows.flatMap((row) => (row.kind === 'trace' ? [row.trace] : []))
	);
	/** The instances that did not answer the last read. */
	readonly silent: TraceInstanceStatus[] = $derived(this.instances.filter((instance) => !instance.answered));
	/** The summary of the selected execution, when the list has it. */
	readonly selectedSummary: TraceSummary | undefined = $derived(
		this.selectedId === undefined ? undefined : this.traces.find((trace) => trace.id === this.selectedId)
	);
	/** The transitions that light the path of the selected execution (its replays left out). */
	readonly path = $derived(this.selected ? pathTransitions(this.selected) : []);

	constructor(id: string, options: TraceStoreOptions) {
		this.id = id;
		this.#api = options.api;
		this.#open = options.eventSource ?? ((url) => new EventSource(url));
		this.#limit = options.limit ?? 100;
		this.#retry = options.retry ?? { first: 1000, longest: 15_000 };
		this.#now = options.now ?? (() => new Date());
		this.#mostStates = options.mostStates ?? 40;
	}

	/** Starts following: the stream first, then the list. */
	start(): void {
		if (this.#started || this.#closed) return;
		this.#started = true;
		this.#openStream();
		void this.refresh();
	}

	/** Stops following; what is known stays. */
	stop(): void {
		this.#started = false;
		clearTimeout(this.#retryTimer);
		this.#source?.close();
		this.#source = undefined;
		this.live = 'off';
	}

	get started(): boolean {
		return this.#started;
	}

	/** Applies a filter: the list is read again, and the stream opened again with it. */
	setFilter(filter: TraceFilter): void {
		const next = cleanFilter(filter);
		if (sameFilter(next, this.filter) && this.loaded) return;
		this.filter = next;
		this.rows = [];
		this.loaded = false;
		if (!this.#started) return;
		this.#source?.close();
		this.#openStream();
		void this.refresh();
	}

	/** Reads the list again and merges it with what is there. */
	async refresh(): Promise<void> {
		const generation = ++this.#listGeneration;
		const filter = this.filter;
		this.loading = true;
		try {
			const answer = await this.#api.listTraces(this.id, { ...filter, limit: this.#limit });
			if (generation !== this.#listGeneration || this.#closed) return;
			this.rows = mergeList(this.rows, answer.traces);
			this.instances = answer.instances;
			this.complete = answer.complete;
			this.loaded = true;
			this.listProblem = undefined;
		} catch (error) {
			if (generation !== this.#listGeneration || this.#closed) return;
			this.listProblem = traceProblemOf(problemOf(error, 'The executions cannot be read'));
		} finally {
			if (generation === this.#listGeneration) this.loading = false;
		}
	}

	/** Selects an execution (or none), and reads its transitions. */
	select(traceId: string | undefined): void {
		if (traceId === this.selectedId && (this.selected?.id === traceId || this.selectedLoading)) return;
		this.selectedId = traceId;
		this.selected = undefined;
		this.selectedProblem = undefined;
		if (traceId === undefined) {
			this.selectedLoading = false;
			return;
		}
		void this.#loadSelected(traceId);
	}

	/** Reads the selected execution again, as after a search that did not finish in time. */
	retrySelected(): void {
		if (this.selectedId === undefined) return;
		void this.#loadSelected(this.selectedId);
	}

	async #loadSelected(traceId: string): Promise<void> {
		const generation = ++this.#selectGeneration;
		this.selectedLoading = true;
		this.selectedProblem = undefined;
		// With every execution of its message: the answer's `exec` says which is this one,
		// and the path keeps those linked to it (see pathTransitions).
		try {
			const trace = await this.#api.getTrace(this.id, traceId, { related: true });
			if (generation !== this.#selectGeneration || this.#closed) return;
			this.selected = trace;
		} catch (error) {
			if (generation !== this.#selectGeneration || this.#closed) return;
			this.selectedProblem = traceProblemOf(problemOf(error, 'The execution cannot be read'));
		} finally {
			if (generation === this.#selectGeneration) this.selectedLoading = false;
		}
	}

	/** The message read at a state of an execution, with its parent; `undefined` before it is asked for. */
	stateOf(traceId: string, stateId: string): StateEntry | undefined {
		return this.#states.get(stateKey(traceId, stateId));
	}

	/**
	 * Reads the message at a state (and at its parent), once; again when
	 * asked. The messages read are kept for the few dozen states opened last
	 * (they hold payloads: not more than the page needs), the one asked for
	 * becoming the newest.
	 */
	async loadState(traceId: string, stateId: string, again = false): Promise<void> {
		const key = stateKey(traceId, stateId);
		const known = this.#states.get(key);
		if (known?.loading) return;
		if (known && !again) {
			// Opened again: the newest of the cache.
			this.#states.delete(key);
			this.#states.set(key, known);
			return;
		}
		const generation = this.#stateGeneration;
		this.#keep(key, { loading: true });
		try {
			const value = await this.#api.getTraceState(this.id, traceId, stateId, { parent: true });
			if (this.#closed || generation !== this.#stateGeneration) return;
			this.#keep(key, { loading: false, value });
		} catch (error) {
			if (this.#closed || generation !== this.#stateGeneration) return;
			this.#keep(key, { loading: false, problem: traceProblemOf(problemOf(error, 'The message cannot be read'), 'message') });
		}
	}

	/** Keeps an entry as the newest, and lets the oldest go beyond the bound. */
	#keep(key: string, entry: StateEntry): void {
		this.#states.delete(key);
		this.#states.set(key, entry);
		for (const oldest of this.#states.keys()) {
			if (this.#states.size <= this.#mostStates) break;
			if (oldest !== key) this.#states.delete(oldest);
		}
	}

	/** How many messages are kept now. */
	get keptStates(): number {
		return this.#states.size;
	}

	/**
	 * Forgets every message read, and what is on its way: when the page loses
	 * access to payloads, or leaves the integration.
	 */
	forgetStates(): void {
		this.#stateGeneration++;
		this.#states.clear();
	}

	#openStream(): void {
		const source = this.#open(traceEventsUrl(this.id, this.filter));
		this.#source = source;
		this.live = this.#lostLive ? 'reconnecting' : 'connecting';
		const current = () => this.#source === source && this.#started;

		source.addEventListener('open', () => {
			if (!current()) return;
			this.live = 'live';
			this.#attempts = 0;
			// What ended while the stream was down was not sent: read the list again.
			if (this.#lostLive) {
				this.#lostLive = false;
				void this.refresh();
			}
		});
		source.addEventListener('trace.appended', (event) => {
			if (!current()) return;
			this.live = 'live';
			const data = parse<object>(event);
			if (!data || !isSummary(data)) return;
			this.rows = appendTrace(this.rows, data, this.filter);
		});
		source.addEventListener('trace.gap', (event) => {
			if (!current()) return;
			this.live = 'live';
			const data = parse<object>(event);
			if (!data || !isGap(data)) return;
			this.rows = appendGap(this.rows, data, this.#now().toISOString(), ++this.#gaps);
		});
		source.addEventListener('ping', () => {
			if (current()) this.live = 'live';
		});
		source.addEventListener('error', () => {
			if (!current()) return;
			this.live = 'reconnecting';
			this.#lostLive = true;
			// The browser retries by itself unless it gave up (an answer that is not a stream).
			if (source.readyState !== CLOSED) return;
			source.close();
			this.#source = undefined;
			this.#attempts += 1;
			clearTimeout(this.#retryTimer);
			this.#retryTimer = setTimeout(() => {
				if (this.#started && !this.#source) this.#openStream();
			}, backoff(this.#attempts, this.#retry.first, this.#retry.longest));
		});
	}

	/** Stops everything; answers that arrive later change nothing. */
	close(): void {
		this.#closed = true;
		this.stop();
		this.forgetStates();
	}
}
