// DraftStore owns the draft of one integration: its source, validation,
// graph and changes, and every request that changes it (edits, a new source,
// save, discard). Requests run one at a time, in the order they were made,
// and each answer is applied in that order: a later answer never loses to an
// earlier one, and a field committed while the previous edit is on its way
// is sent after it, on top of its result.

import { ApiError, type Api } from '../api/client.ts';
import type { Diagnostic, Draft, Edit, Problem, VersionDetail } from '../api/types.ts';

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
	diagnostics?: Diagnostic[];
}

function problemOf(error: unknown): Problem {
	return error instanceof ApiError ? error.problem : { title: 'The request failed', status: 0, detail: String(error) };
}

/**
 * Tells a 409 on save apart by its title, as the contract says: the draft is
 * based on an older version, or it does not differ from its base.
 */
export function saveConflictKind(problem: Problem): 'stale' | 'unchanged' {
	const text = `${problem.title} ${problem.detail ?? ''}`.toLowerCase();
	if (/differ|nothing|no change|unchanged|identical|same as/.test(text)) return 'unchanged';
	return 'stale';
}

export class DraftStore {
	readonly id: string;
	/** The draft; `undefined` when there is none (or before it was fetched). */
	draft = $state.raw<Draft>();
	/** Whether the store asked the Factory at least once. */
	loaded = $state(false);
	/** How many requests are queued or running. */
	pending = $state(0);
	problem = $state.raw<DraftProblem>();

	readonly #api: DraftApi;
	#queue: Promise<unknown> = Promise.resolve();
	#closed = false;

	constructor(id: string, api: DraftApi) {
		this.id = id;
		this.#api = api;
	}

	get busy(): boolean {
		return this.pending > 0;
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

	/** Fetches the draft. */
	load(): Promise<void> {
		return this.#enqueue(async () => {
			try {
				const draft = await this.#api.getDraft(this.id);
				if (this.#closed) return;
				this.draft = draft;
				this.loaded = true;
			} catch (error) {
				if (this.#closed) return;
				const problem = problemOf(error);
				this.problem = { action: 'load', kind: 'refused', ...problem };
			}
		});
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
				this.problem = undefined;
				return true;
			} catch (error) {
				if (this.#closed) return false;
				this.problem = { action: 'source', kind: 'refused', ...problemOf(error) };
				return false;
			}
		});
	}

	/** Saves the draft as the next version. Answers the version, or `undefined` when it was refused. */
	save(message?: string): Promise<VersionDetail | undefined> {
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
				if (problem.status === 404) this.draft = undefined;
				return undefined;
			}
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

	/** Answers that arrive after this change nothing. */
	close(): void {
		this.#closed = true;
	}
}
