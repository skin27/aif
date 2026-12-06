// FleetStore owns the tiles. It is fed by one server-sent-events stream:
// `fleet.snapshot` is the whole truth and replaces everything, `fleet.delta`
// replaces or adds the summaries it carries and drops the ids it names.
// Nothing is replayed after a reconnect, so the snapshot of a new connection
// replaces what the store had.
//
// The Factory sends an event `ping` every 15 seconds. A stream that delivers
// nothing at all for 40 seconds is dead, even when the connection still looks
// open (a proxy can hold it): the store closes it and opens a new one, as
// when it drops.
//
// It also owns what hangs on a tile between a click and the stream's answer:
// the pending Play or Stop, and the problem of a call that failed; since
// slice 4 also the number of instances asked for that the stream has not
// confirmed yet, and why the last scale did not work.
//
// And what the stream told before and no longer tells: a summary of a
// stopped integration says 0 instances desired, not how many its next Play
// starts, so the number last seen (or asked for) is remembered; and a
// rollout leaves the summary once it completed, so one seen progressing is
// remembered as complete (see `rememberRollout`).
//
// The stream carries more than the fleet (`change.updated` since slice 3).
// The store owns the stream, not those events: another store subscribes to
// them, and to `fleet.snapshot` to know when it may have missed some.

import { ApiError, type Api } from '../api/client.ts';
import type {
	DesiredState,
	FleetDelta,
	FleetSnapshot,
	IntegrationSummary,
	Problem,
	Rollout
} from '../api/types.ts';
import { rememberRollout } from '../scaling.ts';

/**
 * `connecting`: the first connection is being made.
 * `live`: the stream is open and its snapshot has arrived.
 * `reconnecting`: the stream failed; what the store holds is the last known state.
 */
export type ConnectionState = 'connecting' | 'live' | 'reconnecting';

/** The part of `EventSource` the store uses, so that a test can stand in for it. */
export interface FleetEventSource {
	readonly readyState: number;
	addEventListener(type: string, listener: (event: MessageEvent) => void): void;
	close(): void;
}

/** `EventSource.CLOSED`: the browser gave up and will not reconnect by itself. */
const CLOSED = 2;

export type FleetCommand = 'play' | 'stop';

/** Why the last Play or Stop of an integration did not work. */
export interface CommandProblem {
	command: FleetCommand;
	title: string;
	detail?: string;
}

export interface FleetStoreOptions {
	/** Where the stream is. */
	url?: string;
	/** Makes the stream. The default is the browser's `EventSource`. */
	eventSource?: (url: string) => FleetEventSource;
	/** Play and Stop, and scale. Without it the store only listens. */
	api?: Pick<Api, 'play' | 'stop'> & Partial<Pick<Api, 'scale'>>;
	/** The clock, for tests. */
	now?: () => Date;
	/** The first and the longest wait before the store opens a stream again, in milliseconds. */
	retry?: { first: number; longest: number };
	/** How long an accepted Play or Stop may stay unconfirmed by a live stream, in milliseconds. */
	confirmWithin?: number;
	/** How long a stream may deliver no event at all before it counts as dead, in milliseconds. */
	deadAfter?: number;
}

const DESIRED: Record<FleetCommand, DesiredState> = { play: 'running', stop: 'stopped' };

const byName = new Intl.Collator('en', { numeric: true, sensitivity: 'base' });

function compare(a: IntegrationSummary, b: IntegrationSummary): number {
	return byName.compare(a.name, b.name) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);
}

/** Whether two maps hold the same values for the same keys (values compared as they are, or as JSON for objects). */
function sameEntries<V>(a: ReadonlyMap<string, V>, b: ReadonlyMap<string, V>): boolean {
	if (a.size !== b.size) return false;
	for (const [key, value] of a) {
		if (!b.has(key)) return false;
		const other = b.get(key);
		if (value === other) continue;
		if (typeof value !== 'object' || JSON.stringify(value) !== JSON.stringify(other)) return false;
	}
	return true;
}

function parse<T>(event: MessageEvent): T | undefined {
	try {
		const data: unknown = JSON.parse(String(event.data));
		return typeof data === 'object' && data !== null ? (data as T) : undefined;
	} catch {
		return undefined;
	}
}

export class FleetStore {
	/** The state of the stream. */
	connection = $state<ConnectionState>('connecting');
	/** When the stream last delivered an event; `undefined` before the first. */
	lastHeardAt = $state<Date>();
	/**
	 * When the live stream was lost; `undefined` while it is live and before it
	 * ever was. A live stream that sends nothing means that nothing changed, so
	 * the tiles are the truth up to this moment, however long ago the last
	 * event was.
	 */
	lostAt = $state<Date>();
	/** Whether a snapshot ever arrived: before that, an empty fleet is not known to be empty. */
	loaded = $state(false);

	// Replaced as a whole on every event: summaries are immutable values, and a
	// tile whose summary is the same object as before is not touched.
	#byId = $state.raw<ReadonlyMap<string, IntegrationSummary>>(new Map());
	#pending = $state.raw<ReadonlyMap<string, FleetCommand>>(new Map());
	#problems = $state.raw<ReadonlyMap<string, CommandProblem>>(new Map());
	/** The number of instances asked for, until the stream shows it. */
	#scaleTargets = $state.raw<ReadonlyMap<string, number>>(new Map());
	#scaleProblems = $state.raw<ReadonlyMap<string, Problem>>(new Map());
	/** The number of instances last seen desired while running, or asked for since. */
	#wanted = $state.raw<ReadonlyMap<string, number>>(new Map());
	#rollouts = $state.raw<ReadonlyMap<string, Rollout>>(new Map());
	/** Integrations whose scale call is on its way: the stream may still show the number before it. */
	readonly #scaleSending = new Set<string>();
	#scaleTimers = new Map<string, ReturnType<typeof setTimeout>>();

	/** Every integration, sorted by name. */
	readonly integrations: IntegrationSummary[] = $derived([...this.#byId.values()].sort(compare));

	readonly #url: string;
	readonly #open: (url: string) => FleetEventSource;
	readonly #api?: Pick<Api, 'play' | 'stop'> & Partial<Pick<Api, 'scale'>>;
	readonly #now: () => Date;
	readonly #retry: { first: number; longest: number };
	readonly #confirmWithin: number;
	readonly #deadAfter: number;

	#source?: FleetEventSource;
	/** Whether the current connection delivered its snapshot. */
	#synced = false;
	#started = false;
	#retryDelay: number;
	#retryTimer?: ReturnType<typeof setTimeout>;
	#watchdog?: ReturnType<typeof setTimeout>;
	#confirmTimers = new Map<string, ReturnType<typeof setTimeout>>();
	readonly #subscribers = new Map<string, Set<(data: object) => void>>();
	readonly #attached = new WeakMap<FleetEventSource, Set<string>>();

	constructor(options: FleetStoreOptions = {}) {
		this.#url = options.url ?? '/api/events';
		this.#open = options.eventSource ?? ((url) => new EventSource(url));
		this.#api = options.api;
		this.#now = options.now ?? (() => new Date());
		this.#retry = options.retry ?? { first: 1000, longest: 10_000 };
		this.#confirmWithin = options.confirmWithin ?? 10_000;
		this.#deadAfter = options.deadAfter ?? 40_000;
		this.#retryDelay = this.#retry.first;
	}

	/** One integration, or `undefined` when the fleet has none with that id. */
	get(id: string): IntegrationSummary | undefined {
		return this.#byId.get(id);
	}

	/** The Play or Stop of this integration that the stream has not confirmed yet. */
	pending(id: string): FleetCommand | undefined {
		return this.#pending.get(id);
	}

	/** Why the last Play or Stop of this integration did not work. */
	problem(id: string): CommandProblem | undefined {
		return this.#problems.get(id);
	}

	/** The number of instances asked for that the stream has not shown yet. */
	scaleTarget(id: string): number | undefined {
		return this.#scaleTargets.get(id);
	}

	/** Why the last scale of this integration did not work: the Factory's problem, detail and code included. */
	scaleProblem(id: string): Problem | undefined {
		return this.#scaleProblems.get(id);
	}

	/**
	 * How many instances the integration should run: while it runs, what the
	 * summary says; while it is stopped, the number last seen or asked for,
	 * or `undefined` when this page never knew it (the summary says 0 then).
	 */
	wanted(id: string): number | undefined {
		const summary = this.#byId.get(id);
		if (summary?.desiredState === 'running' && summary.replicas.desired > 0) return summary.replicas.desired;
		return this.#wanted.get(id);
	}

	/** The rollout to show: the summary's, or one seen progressing that completed since. */
	rollout(id: string): Rollout | undefined {
		return this.#rollouts.get(id);
	}

	/** Opens the stream. Calling it again while it is open does nothing. */
	connect(): void {
		if (this.#started) return;
		this.#started = true;
		this.#openStream();
	}

	/** Closes the stream and forgets every timer. The tiles stay as they are. */
	disconnect(): void {
		this.#started = false;
		clearTimeout(this.#retryTimer);
		this.#retryTimer = undefined;
		clearTimeout(this.#watchdog);
		this.#watchdog = undefined;
		for (const timer of this.#confirmTimers.values()) clearTimeout(timer);
		this.#confirmTimers.clear();
		for (const timer of this.#scaleTimers.values()) clearTimeout(timer);
		this.#scaleTimers.clear();
		this.#source?.close();
		this.#source = undefined;
		this.#synced = false;
	}

	play(id: string): Promise<void> {
		return this.#command(id, 'play');
	}

	stop(id: string): Promise<void> {
		return this.#command(id, 'stop');
	}

	/**
	 * Asks for `replicas` instances. The number shows at once as the target;
	 * asked again before the answer, only the last number is sent next, so
	 * that a few quick presses make two calls, not one each. The target stays
	 * until the stream shows the number (while stopped, the answer is enough:
	 * the summary says 0 then). A refusal is kept with its code and detail.
	 */
	async scale(id: string, replicas: number): Promise<void> {
		const api = this.#api;
		if (!api?.scale) return;
		this.dismissScaleProblem(id);
		this.#setScaleTarget(id, replicas);
		if (this.#scaleSending.has(id)) return;
		this.#scaleSending.add(id);
		clearTimeout(this.#scaleTimers.get(id));
		this.#scaleTimers.delete(id);
		try {
			for (;;) {
				const sent = this.#scaleTargets.get(id);
				if (sent === undefined) return;
				try {
					await api.scale(id, { replicas: sent });
				} catch (error) {
					const problem: Problem =
						error instanceof ApiError ? error.problem : { title: 'The request failed', status: 0, detail: String(error) };
					this.#setScaleTarget(id, undefined);
					this.#scaleProblems = new Map(this.#scaleProblems).set(id, problem);
					return;
				}
				this.#wanted = new Map(this.#wanted).set(id, sent);
				if (this.#scaleTargets.get(id) === sent) break;
			}
		} finally {
			this.#scaleSending.delete(id);
		}
		this.#settle();
		this.#awaitScale(id);
	}

	dismissScaleProblem(id: string): void {
		if (!this.#scaleProblems.has(id)) return;
		const next = new Map(this.#scaleProblems);
		next.delete(id);
		this.#scaleProblems = next;
	}

	/**
	 * Calls `handler` with the data (parsed JSON) of every event `type` of the
	 * stream, on this connection and every later one. Answers a function that
	 * stops it. Subscribing to `fleet.snapshot` tells of every (re)connection,
	 * after the store took the snapshot in.
	 */
	subscribe(type: string, handler: (data: object) => void): () => void {
		let handlers = this.#subscribers.get(type);
		if (!handlers) {
			handlers = new Set();
			this.#subscribers.set(type, handlers);
		}
		handlers.add(handler);
		if (this.#source) this.#attach(this.#source, type);
		return () => {
			handlers.delete(handler);
		};
	}

	/** Takes the problem of an integration away, as the user asked. */
	dismissProblem(id: string): void {
		if (!this.#problems.has(id)) return;
		const next = new Map(this.#problems);
		next.delete(id);
		this.#problems = next;
	}

	#openStream(): void {
		const source = this.#open(this.#url);
		this.#source = source;
		this.#synced = false;

		// A listener of a stream that was replaced must not touch the store.
		const current = () => this.#source === source;
		this.#watch(source);

		source.addEventListener('fleet.snapshot', (event) => {
			if (!current()) return;
			const snapshot = parse<FleetSnapshot>(event);
			if (!snapshot || !Array.isArray(snapshot.integrations)) return;
			this.#watch(source);
			this.#byId = new Map(snapshot.integrations.map((summary) => [summary.id, summary]));
			this.#remember(snapshot.integrations, [], snapshot.at, true);
			this.#synced = true;
			this.loaded = true;
			this.connection = 'live';
			this.lastHeardAt = this.#now();
			this.lostAt = undefined;
			this.#retryDelay = this.#retry.first;
			this.#settle();
		});

		source.addEventListener('fleet.delta', (event) => {
			// A delta only means something on top of the snapshot of its own connection.
			if (!current() || !this.#synced) return;
			const delta = parse<FleetDelta>(event);
			if (!delta) return;
			this.#watch(source);
			const next = new Map(this.#byId);
			for (const summary of delta.changed ?? []) next.set(summary.id, summary);
			for (const id of delta.removed ?? []) next.delete(id);
			this.#byId = next;
			this.#remember(delta.changed ?? [], delta.removed ?? [], delta.at, false);
			this.lastHeardAt = this.#now();
			this.#settle();
		});

		// A ping says only that the stream is alive.
		source.addEventListener('ping', () => {
			if (!current()) return;
			this.#watch(source);
			if (this.#synced) this.lastHeardAt = this.#now();
		});

		source.addEventListener('error', () => {
			if (!current()) return;
			this.#lose();
			// While the browser retries by itself (CONNECTING) there is nothing to
			// do. It gives up on an answer that is not a stream, such as the 502 of
			// a proxy in front of a Factory that is down: then the store retries.
			// The watch goes on meanwhile: a reconnect of the browser's that hangs
			// is silence too, and after 40 seconds of it the store starts over.
			if (source.readyState !== CLOSED) return;
			this.#reopenLater(source);
		});

		for (const type of this.#subscribers.keys()) this.#attach(source, type);
	}

	/** Passes the events `type` of `source` to their subscribers, once per source. */
	#attach(source: FleetEventSource, type: string): void {
		const attached = this.#attached.get(source) ?? new Set<string>();
		if (attached.has(type)) return;
		attached.add(type);
		this.#attached.set(source, attached);
		source.addEventListener(type, (event) => {
			if (this.#source !== source) return;
			// Any event says the stream is alive (the store's own listener said so for its own).
			if (type !== 'fleet.snapshot' && type !== 'fleet.delta' && type !== 'ping') this.#watch(source);
			const data = parse<object>(event);
			if (!data) return;
			for (const handler of this.#subscribers.get(type) ?? []) handler(data);
		});
	}

	/** The live stream is lost: what the store holds is the last known state. */
	#lose(): void {
		if (this.#synced) this.lostAt = this.#now();
		this.#synced = false;
		this.connection = 'reconnecting';
	}

	/** Closes `source` and opens a new stream after the retry delay. */
	#reopenLater(source: FleetEventSource): void {
		clearTimeout(this.#watchdog);
		this.#watchdog = undefined;
		source.close();
		if (this.#source === source) this.#source = undefined;
		clearTimeout(this.#retryTimer);
		this.#retryTimer = setTimeout(() => {
			this.#retryTimer = undefined;
			if (this.#started) this.#openStream();
		}, this.#retryDelay);
		this.#retryDelay = Math.min(this.#retryDelay * 2, this.#retry.longest);
	}

	/** (Re)starts the count of silence of `source`; at its end the stream is dead. */
	#watch(source: FleetEventSource): void {
		clearTimeout(this.#watchdog);
		this.#watchdog = setTimeout(() => {
			this.#watchdog = undefined;
			if (this.#source !== source || !this.#started) return;
			this.#lose();
			this.#reopenLater(source);
		}, this.#deadAfter);
	}

	async #command(id: string, command: FleetCommand): Promise<void> {
		if (!this.#api || this.#pending.has(id)) return;
		this.dismissProblem(id);
		this.#setPending(id, command);
		try {
			await (command === 'play' ? this.#api.play(id) : this.#api.stop(id));
		} catch (error) {
			this.#setPending(id, undefined);
			const problem: Problem =
				error instanceof ApiError
					? error.problem
					: { title: 'The request failed', status: 0, detail: String(error) };
			this.#setProblem(id, { command, title: problem.title, detail: problem.detail });
			return;
		}
		// Accepted. The button stays pending until the stream shows the new
		// desired state; the stream may already have done so.
		this.#settle();
		if (this.#pending.get(id) === command) this.#awaitConfirmation(id, command);
	}

	/**
	 * Takes in what summaries say beyond themselves: the number of instances
	 * of a running integration, and its rollout. A snapshot (`all`) is the
	 * whole fleet: what it does not name is forgotten.
	 */
	#remember(summaries: readonly IntegrationSummary[], removed: readonly string[], at: string | undefined, all: boolean): void {
		const when = typeof at === 'string' ? at : this.#now().toISOString();
		const wanted = new Map(all ? [] : this.#wanted);
		const rollouts = new Map(all ? [] : this.#rollouts);
		if (all) {
			// Kept for the integrations still there: a stopped one says 0 again.
			for (const summary of summaries) {
				const known = this.#wanted.get(summary.id);
				if (known !== undefined) wanted.set(summary.id, known);
			}
		}
		for (const summary of summaries) {
			if (summary.desiredState === 'running' && summary.replicas.desired > 0) wanted.set(summary.id, summary.replicas.desired);
			const previous = this.#rollouts.get(summary.id);
			const rollout = rememberRollout(previous, summary, when);
			if (rollout) rollouts.set(summary.id, rollout);
			else rollouts.delete(summary.id);
		}
		for (const id of removed) {
			wanted.delete(id);
			rollouts.delete(id);
		}
		if (!sameEntries(wanted, this.#wanted)) this.#wanted = wanted;
		if (!sameEntries(rollouts, this.#rollouts)) this.#rollouts = rollouts;
	}

	/** Ends every pending command that the tiles now confirm, or whose integration is gone. */
	#settle(): void {
		this.#settleScale();
		if (this.#pending.size === 0) return;
		let next: Map<string, FleetCommand> | undefined;
		for (const [id, command] of this.#pending) {
			const summary = this.#byId.get(id);
			if (summary && summary.desiredState !== DESIRED[command]) continue;
			next ??= new Map(this.#pending);
			next.delete(id);
			clearTimeout(this.#confirmTimers.get(id));
			this.#confirmTimers.delete(id);
		}
		if (next) this.#pending = next;
	}

	/** A pending button must not spin for ever when a live stream never confirms. */
	#awaitConfirmation(id: string, command: FleetCommand): void {
		clearTimeout(this.#confirmTimers.get(id));
		this.#confirmTimers.set(
			id,
			setTimeout(() => {
				this.#confirmTimers.delete(id);
				if (this.#pending.get(id) !== command) return;
				if (this.connection !== 'live') {
					// The snapshot of the next connection will tell.
					this.#awaitConfirmation(id, command);
					return;
				}
				this.#setPending(id, undefined);
				this.#setProblem(id, {
					command,
					title: 'Not confirmed',
					detail: 'The Factory accepted the request, but the live stream has not shown the change.'
				});
			}, this.#confirmWithin)
		);
	}

	/** Ends every scale target the stream now shows, whose integration is stopped (0 then) or gone. */
	#settleScale(): void {
		if (this.#scaleTargets.size === 0) return;
		let next: Map<string, number> | undefined;
		for (const [id, target] of this.#scaleTargets) {
			if (this.#scaleSending.has(id)) continue;
			const summary = this.#byId.get(id);
			if (summary && summary.desiredState === 'running' && summary.replicas.desired !== target) continue;
			next ??= new Map(this.#scaleTargets);
			next.delete(id);
			clearTimeout(this.#scaleTimers.get(id));
			this.#scaleTimers.delete(id);
		}
		if (next) this.#scaleTargets = next;
	}

	/** A target the stream never shows does not stay for ever: the summary is the truth then. */
	#awaitScale(id: string): void {
		if (!this.#scaleTargets.has(id)) return;
		clearTimeout(this.#scaleTimers.get(id));
		this.#scaleTimers.set(
			id,
			setTimeout(() => {
				this.#scaleTimers.delete(id);
				if (this.#scaleSending.has(id) || !this.#scaleTargets.has(id)) return;
				if (this.connection !== 'live') {
					this.#awaitScale(id);
					return;
				}
				this.#setScaleTarget(id, undefined);
			}, this.#confirmWithin)
		);
	}

	#setScaleTarget(id: string, replicas: number | undefined): void {
		const next = new Map(this.#scaleTargets);
		if (replicas === undefined) next.delete(id);
		else next.set(id, replicas);
		this.#scaleTargets = next;
	}

	#setPending(id: string, command: FleetCommand | undefined): void {
		const next = new Map(this.#pending);
		if (command) next.set(id, command);
		else next.delete(id);
		this.#pending = next;
	}

	#setProblem(id: string, problem: CommandProblem): void {
		this.#problems = new Map(this.#problems).set(id, problem);
	}
}
