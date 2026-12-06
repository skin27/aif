// ChangesStore owns the change requests this page knows: the pending ones,
// which wait for a human, and the decided ones it saw. It is fed by the
// fleet stream (`change.updated`, whenever one is created or decided), by
// `GET /api/changes?status=pending` on load and after every reconnect
// (nothing is replayed, so a decision made meanwhile is asked for), by the
// turn of the assistant (`change.created`), and by the answers to Approve and
// Reject. So a decision made in one tab shows in every other.
//
// A change request goes from pending to decided once and never back: an
// event that says pending about one already decided is older news, and is
// dropped.
//
// The list and `change.updated` leave the review's diff out, to stay small;
// only the change request itself (`GET /api/changes/{id}`) carries it. So a
// copy without a diff never takes away a diff this page has, and the store
// knows which change requests it has read whole: for those, no diff means
// there is none (nothing deployed yet, or both versions equal).

import { ApiError, type Api } from '../api/client.ts';
import type { ChangeRequest, Problem } from '../api/types.ts';

export type ChangesApi = Pick<
	Api,
	'listChangeRequests' | 'getChangeRequest' | 'approveChangeRequest' | 'rejectChangeRequest'
>;

export type Decision = 'approve' | 'reject';

/** Why the last Approve or Reject of a change request did not go through. */
export interface DecisionProblem {
	decision: Decision;
	status: number;
	title: string;
	detail?: string;
}

/** The part of FleetStore this store listens to. */
export interface ChangeStream {
	subscribe(type: string, handler: (data: object) => void): () => void;
}

const newestFirst = (a: ChangeRequest, b: ChangeRequest) =>
	a.createdAt < b.createdAt ? 1 : a.createdAt > b.createdAt ? -1 : a.id < b.id ? 1 : -1;

const decidedFirst = (a: ChangeRequest, b: ChangeRequest) => {
	const at = (change: ChangeRequest) => change.decidedAt ?? change.createdAt;
	return at(a) < at(b) ? 1 : at(a) > at(b) ? -1 : newestFirst(a, b);
};

function isChange(value: object): value is ChangeRequest {
	const change = value as Partial<ChangeRequest>;
	return typeof change.id === 'string' && typeof change.status === 'string' && typeof change.payloadHash === 'string';
}

function problemOf(error: unknown, title: string): Problem {
	return error instanceof ApiError ? error.problem : { title, status: 0, detail: String(error) };
}

export class ChangesStore {
	/** Whether the pending list was read once. */
	loaded = $state(false);
	/** Why the pending list could not be read, the last time. */
	loadProblem = $state.raw<Problem>();

	#byId = $state.raw<ReadonlyMap<string, ChangeRequest>>(new Map());
	#busy = $state.raw<ReadonlyMap<string, Decision>>(new Map());
	#problems = $state.raw<ReadonlyMap<string, DecisionProblem>>(new Map());
	/** The change requests read whole, diff included when there is one. */
	#whole = $state.raw<ReadonlySet<string>>(new Set());

	/** The change requests that wait for a human, newest first. */
	readonly pending: ChangeRequest[] = $derived(
		[...this.#byId.values()].filter((change) => change.status === 'pending').sort(newestFirst)
	);
	/** The decided ones this page knows, the latest decision first. */
	readonly decided: ChangeRequest[] = $derived(
		[...this.#byId.values()].filter((change) => change.status !== 'pending').sort(decidedFirst)
	);

	readonly #api: ChangesApi;
	readonly #listeners = new Set<(change: ChangeRequest) => void>();
	readonly #fetching = new Map<string, Promise<ChangeRequest | undefined>>();

	constructor(api: ChangesApi) {
		this.#api = api;
	}

	/** Listens to the fleet stream; answers a function that stops it. */
	connect(stream: ChangeStream): () => void {
		const stops = [
			stream.subscribe('change.updated', (data) => {
				if (isChange(data)) this.take(data);
			}),
			// A (re)connection: what was decided meanwhile was not told.
			stream.subscribe('fleet.snapshot', () => void this.load())
		];
		return () => stops.forEach((stop) => stop());
	}

	/** Calls `listener` whenever a change request this page knows is decided. */
	onDecided(listener: (change: ChangeRequest) => void): () => void {
		this.#listeners.add(listener);
		return () => this.#listeners.delete(listener);
	}

	get(id: string): ChangeRequest | undefined {
		return this.#byId.get(id);
	}

	/** The Approve or Reject of this change request that has not been answered yet. */
	busy(id: string): Decision | undefined {
		return this.#busy.get(id);
	}

	problem(id: string): DecisionProblem | undefined {
		return this.#problems.get(id);
	}

	/**
	 * Reads the pending change requests. One this page holds as pending that
	 * is no longer among them was decided meanwhile, and is read again.
	 */
	async load(): Promise<void> {
		let answer: ChangeRequest[];
		try {
			answer = (await this.#api.listChangeRequests({ status: 'pending' })).changes;
		} catch (error) {
			this.loadProblem = problemOf(error, 'The change requests cannot be read');
			return;
		}
		this.loadProblem = undefined;
		this.loaded = true;
		const listed = new Set(answer.map((change) => change.id));
		for (const change of answer) this.take(change);
		const missed = this.pending.filter((change) => !listed.has(change.id));
		await Promise.all(missed.map((change) => this.fetch(change.id)));
	}

	/** Reads one change request (once at a time), and takes it in. */
	fetch(id: string): Promise<ChangeRequest | undefined> {
		const running = this.#fetching.get(id);
		if (running) return running;
		const fetching = this.#api.getChangeRequest(id).then(
			(change) => {
				this.take(change);
				if (!this.#whole.has(id)) this.#whole = new Set(this.#whole).add(id);
				return this.get(id);
			},
			() => undefined
		);
		this.#fetching.set(id, fetching);
		void fetching.finally(() => this.#fetching.delete(id));
		return fetching;
	}

	/** Whether the change request was read whole: then a review without a diff has none. */
	whole(id: string): boolean {
		return this.#whole.has(id) || this.#byId.get(id)?.review.diff !== undefined;
	}

	/** A change request known here, or read when it is not. */
	ensure(id: string): void {
		if (!this.#byId.has(id)) void this.fetch(id);
	}

	/** Takes in what the Factory says a change request is now. */
	take(incoming: ChangeRequest): void {
		const known = this.#byId.get(incoming.id);
		if (known && known.status !== 'pending' && incoming.status === 'pending') return;
		// A copy without the diff (the list, an event) keeps the diff already here.
		const change =
			known?.review.diff && !incoming.review.diff && known.payloadHash === incoming.payloadHash
				? { ...incoming, review: { ...incoming.review, diff: known.review.diff } }
				: incoming;
		if (known && JSON.stringify(known) === JSON.stringify(change)) return;
		this.#byId = new Map(this.#byId).set(change.id, change);
		if (change.status !== 'pending' && known?.status !== change.status) {
			for (const listener of this.#listeners) listener(change);
		}
	}

	/** Approves a change request with the hash of what was shown: the card passes the hash it rendered. */
	approve(id: string, payloadHash: string): Promise<void> {
		return this.#decide(id, 'approve', () => this.#api.approveChangeRequest(id, { payloadHash }));
	}

	/** Rejects a change request, with a reason when one is given. */
	reject(id: string, reason?: string): Promise<void> {
		const why = reason?.trim();
		return this.#decide(id, 'reject', () => this.#api.rejectChangeRequest(id, why ? { reason: why } : {}));
	}

	dismissProblem(id: string): void {
		if (!this.#problems.has(id)) return;
		const next = new Map(this.#problems);
		next.delete(id);
		this.#problems = next;
	}

	async #decide(id: string, decision: Decision, call: () => Promise<ChangeRequest>): Promise<void> {
		if (this.#busy.has(id)) return;
		this.dismissProblem(id);
		this.#busy = new Map(this.#busy).set(id, decision);
		try {
			this.take(await call());
		} catch (error) {
			const problem = problemOf(error, decision === 'approve' ? 'The approval failed' : 'The rejection failed');
			this.#problems = new Map(this.#problems).set(id, {
				decision,
				status: problem.status,
				title: problem.title,
				detail: problem.detail
			});
			// A 409 means it is stale or decided already: show what it is now.
			if (problem.status === 409 || problem.status === 404) await this.fetch(id);
		} finally {
			const next = new Map(this.#busy);
			next.delete(id);
			this.#busy = next;
		}
	}
}
