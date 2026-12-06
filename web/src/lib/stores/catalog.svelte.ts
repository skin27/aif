// CatalogStore owns the catalog entries of the steps: fetched once per name
// when a form needs one, and kept. The catalog is fixed by the runtime image,
// so an entry does not change while the page is open. An entry that could
// not be fetched (a workbench that is down) is asked for again by itself
// after a growing wait (a few times), when it is looked up after that wait,
// and at once on `retry`.

import { SvelteMap } from 'svelte/reactivity';
import { ApiError, type Api } from '../api/client.ts';
import type { CatalogEntry, Problem } from '../api/types.ts';
import { backoff } from '../problem.ts';

export type CatalogLookup =
	| { status: 'loading' }
	| { status: 'found'; entry: CatalogEntry }
	/** The catalog has no step of that name. */
	| { status: 'missing' }
	| { status: 'failed'; problem: Problem };

export interface CatalogStoreOptions {
	/** The clock, for tests. */
	now?: () => number;
	/** How often a failed entry is asked for again by itself. */
	autoRetries?: number;
}

export class CatalogStore {
	readonly #entries = new SvelteMap<string, CatalogLookup>();
	/** Per name that failed: how often in a row, and when it may be asked again. */
	readonly #failures = new Map<string, { attempts: number; again: number }>();
	readonly #api: Pick<Api, 'getCatalogEntry'>;
	readonly #now: () => number;
	readonly #autoRetries: number;

	constructor(api: Pick<Api, 'getCatalogEntry'>, options: CatalogStoreOptions = {}) {
		this.#api = api;
		this.#now = options.now ?? (() => Date.now());
		this.#autoRetries = options.autoRetries ?? 4;
	}

	/** The entry of a step; asks the Factory for it the first time, and again after a failure. */
	lookup(name: string): CatalogLookup {
		const known = this.#entries.get(name);
		if (known && known.status !== 'failed') return known;
		const failure = this.#failures.get(name);
		if (!known || (failure && this.#now() >= failure.again)) {
			// Not written while a component reads it: the fetch starts after this read.
			queueMicrotask(() => void this.load(name));
		}
		return known ?? { status: 'loading' };
	}

	/** Asks again for an entry that failed, at once. */
	retry(name: string): Promise<CatalogLookup> {
		this.#failures.delete(name);
		return this.load(name);
	}

	/** Fetches an entry, unless it is known or on its way. */
	async load(name: string): Promise<CatalogLookup> {
		const known = this.#entries.get(name);
		if (known && known.status !== 'failed') return known;
		const failure = this.#failures.get(name);
		if (known && failure && this.#now() < failure.again) return known;
		this.#entries.set(name, { status: 'loading' });
		let result: CatalogLookup;
		try {
			result = { status: 'found', entry: await this.#api.getCatalogEntry(name) };
			this.#failures.delete(name);
		} catch (error) {
			if (error instanceof ApiError && error.status === 404) {
				result = { status: 'missing' };
			} else {
				result = {
					status: 'failed',
					problem: error instanceof ApiError ? error.problem : { title: 'The catalog failed', status: 0, detail: String(error) }
				};
				const attempts = (this.#failures.get(name)?.attempts ?? 0) + 1;
				const wait = backoff(attempts);
				this.#failures.set(name, { attempts, again: this.#now() + wait });
				if (attempts <= this.#autoRetries) {
					setTimeout(() => {
						const gate = this.#failures.get(name);
						if (gate) gate.again = 0;
						void this.load(name);
					}, wait);
				}
			}
		}
		this.#entries.set(name, result);
		return result;
	}
}
