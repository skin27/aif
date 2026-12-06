// DraftStore owns the draft of one integration: its source, validation,
// graph and changes, and every request that changes it (edits, a new source,
// save, discard). Requests run one at a time, in the order they were made,
// and each answer is applied in that order: a later answer never loses to an
// earlier one, and a field committed or a Save clicked while the previous
// edit is on its way is sent after it, on top of its result.
//
// Until the store knows whether there is a draft, nothing is shown as if
// there were none: a read that failed (a workbench that is down answers 503)
// is tried again after a growing wait, and on `retry()`.

import { ApiError, type Api } from '../api/client.ts';
import type { Diagnostic, Draft, Edit, Problem, VersionDetail } from '../api/types.ts';
import { backoff } from '../problem.ts';

type DraftApi = Pick<Api, 'getDraft' | 'putDraft' | 'editDraft' | 'saveDraft' | 'discardDraft'>;

/**
 * Why the last change did not work, in the words the bar shows.
 * `stale`: saved since by someone else; `unchanged`: nothing to save;
 * `invalid`: the draft does not pass; `refused`: any other refusal.
 */
export interface DraftProblem {
	action: 'edit' | 'source' | 'save' | 'discard' | 'load';
	kind: 'stale' | 'unchanged' | 'invalid' | 'refused';
	title: string;
	detail?: string;
	status: number;
	code?: Problem['code'];
	diagnostics?: Diagnostic[];
}

export interface DraftStoreOptions {
	/** The first and the longest wait before a failed read is tried again, in milliseconds. */
	retry?: { first: number; longest: number };
}

function problemOf(error: unknown): Problem {
	return error instanceof ApiError ? error.problem : { title: 'The request failed', status: 0, detail: String(error) };
}

/** What a 409 on save means, by its `code`: a stale base, nothing to save, or something else. */
export function saveConflictKind(problem: Problem): DraftProblem['kind'] {
	if (problem.code === 'stale-base') return 'stale';
	if (problem.code === 'no-change') return 'unchanged';
	return 'refused';
}

export class DraftStore {
	readonly id: string;
	/** The draft; `undefined` when there is none (or before it was fetched). */
	draft = $state.raw<Draft>();
	/** Whether the store knows if there is a draft. */
	loaded = $state(false);
	/** How many requests are queued or running. */
	pending = $state(0);
	problem = $state.raw<DraftProblem>();

	/** How many saves are queued or running. */
	#saves = $state(0);
	readonly #api: DraftApi;
	readonly #retry: { first: number; longest: number };
	#queue: Promise<unknown> = Promise.resolve();
	#closed = false;
	#loadAttempts = 0;
	/** When a failed read may be tried again. */
	#loadAgain = 0;
	#loading = false;
	#retryTimer?: ReturnType<typeof setTimeout>;

	constructor(id: string, api: DraftApi, options: DraftStoreOptions = {}) {
		this.id = id;
		this.#api = api;
		this.#retry = options.retry ?? { first: 1000, longest: 15_000 };
	}

	get busy(): boolean {
		return this.pending > 0;
	}

	/** Whether a save is queued or running. */
	get saving(): boolean {
		return this.#saves > 0;
	}

	/** Runs `work` after every request made before it. */
	#enqueue<T>(work: () => Promise<T>): Promise<T> {
		this.pending += 1;
		const run = this.#queue.then(work, work);
		this.#queue = run.then(
			() => undefined,
			() => undefined
		);
		return run.finally(() => {
			this.pending -= 1;
		});
	}

	/** Fetches the draft. A failure is tried again after a growing wait, until the store knows. */
	load(): Promise<void> {
		clearTimeout(this.#retryTimer);
		this.#retryTimer = undefined;
		this.#loading = true;
		return this.#enqueue(async () => {
			try {
				const draft = await this.#api.getDraft(this.id);
				if (this.#closed) return;
				this.draft = draft;
				this.loaded = true;
				this.#loadAttempts = 0;
				if (this.problem?.action === 'load') this.problem = undefined;
			} catch (error) {
				if (this.#closed) return;
				this.problem = { action: 'load', kind: 'refused', ...problemOf(error) };
				this.#loadAttempts += 1;
				const wait = backoff(this.#loadAttempts, this.#retry.first, this.#retry.longest);
				this.#loadAgain = Date.now() + wait;
				// A missing integration does not come back by waiting.
				if (!this.loaded && problemOf(error).status !== 404) {
					this.#retryTimer = setTimeout(() => {
						this.#retryTimer = undefined;
						if (!this.#closed && !this.loaded) void this.load();
					}, wait);
				}
			} finally {
				this.#loading = false;
			}
		});
	}

	/**
	 * Fetches the draft while the store does not know it yet, unless a read is
	 * on its way or the wait after a failed one is not over: on a sign of
	 * life, such as a stream event.
	 */
	loadIfDue(): void {
		if (this.loaded || this.#loading || Date.now() < this.#loadAgain) return;
		void this.load();
	}

	/** Tries a failed read again at once. */
	retry(): Promise<void> {
		return this.load();
	}

	/**
	 * Applies edits. Without a draft one is made from `baseVersion`. Answers
	 * whether they were applied.
	 */
	edit(edits: Edit[], baseVersion?: number): Promise<boolean> {
		return this.#enqueue(async () => {
			try {
				const body = this.draft || baseVersion === undefined ? { edits } : { edits, baseVersion };
				const draft = await this.#api.editDraft(this.id, body);
				if (this.#closed) return false;
				this.draft = draft;
				this.loaded = true;
				this.problem = undefined;
				return true;
			} catch (error) {
				if (this.#closed) return false;
				const problem = problemOf(error);
				this.problem = {
					action: 'edit',
					kind: problem.status === 409 ? 'invalid' : 'refused',
					...problem
				};
				return false;
			}
		});
	}

	/** Replaces the source of the draft; makes one from `baseVersion` when there is none. */
	putSource(source: string, baseVersion?: number): Promise<boolean> {
		return this.#enqueue(async () => {
			try {
				const body = this.draft || baseVersion === undefined ? { source } : { source, baseVersion };
				const draft = await this.#api.putDraft(this.id, body);
				if (this.#closed) return false;
				this.draft = draft;
				this.loaded = true;
				this.problem = undefined;
				return true;
			} catch (error) {
				if (this.#closed) return false;
				this.problem = { action: 'source', kind: 'refused', ...problemOf(error) };
				return false;
			}
		});
	}

	/**
	 * Saves the draft as the next version, after every edit made before.
	 * Answers the version, or `undefined` when it was refused.
	 */
	save(message?: string): Promise<VersionDetail | undefined> {
		this.#saves += 1;
		return this.#enqueue(async () => {
			try {
				const version = await this.#api.saveDraft(this.id, message ? { message } : {});
				if (this.#closed) return version;
				this.draft = undefined;
				this.problem = undefined;
				return version;
			} catch (error) {
				if (this.#closed) return undefined;
				const problem = problemOf(error);
				let kind: DraftProblem['kind'] = 'refused';
				if (problem.status === 409) kind = saveConflictKind(problem);
				else if (problem.status === 422) kind = 'invalid';
				this.problem = { action: 'save', kind, ...problem };
				// No draft any more (discarded elsewhere): say so by having none.
				if (problem.status === 404 && problem.code === 'no-draft') this.draft = undefined;
				return undefined;
			}
		}).finally(() => {
			this.#saves -= 1;
		});
	}

	/** Discards the draft. Answers whether it is gone. */
	discard(): Promise<boolean> {
		return this.#enqueue(async () => {
			try {
				await this.#api.discardDraft(this.id);
				if (this.#closed) return true;
				this.draft = undefined;
				this.problem = undefined;
				return true;
			} catch (error) {
				if (this.#closed) return false;
				this.problem = { action: 'discard', kind: 'refused', ...problemOf(error) };
				return false;
			}
		});
	}

	dismissProblem(): void {
		this.problem = undefined;
	}

	/** Answers that arrive after this change nothing, and no read is tried again. */
	close(): void {
		this.#closed = true;
		clearTimeout(this.#retryTimer);
		this.#retryTimer = undefined;
	}
}
