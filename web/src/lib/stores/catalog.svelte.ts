// CatalogStore owns the catalog entries of the steps: fetched once per name
// when a form needs one, and kept. The catalog is fixed by the runtime image,
// so an entry does not change while the page is open.

import { SvelteMap } from 'svelte/reactivity';
import { ApiError, type Api } from '../api/client.ts';
import type { CatalogEntry, Problem } from '../api/types.ts';

export type CatalogLookup =
	| { status: 'loading' }
	| { status: 'found'; entry: CatalogEntry }
	/** The catalog has no step of that name. */
	| { status: 'missing' }
	| { status: 'failed'; problem: Problem };

export class CatalogStore {
	readonly #entries = new SvelteMap<string, CatalogLookup>();
	readonly #api: Pick<Api, 'getCatalogEntry'>;

	constructor(api: Pick<Api, 'getCatalogEntry'>) {
		this.#api = api;
	}

	/** The entry of a step; asks the Factory for it the first time. */
	lookup(name: string): CatalogLookup {
		const known = this.#entries.get(name);
		if (known) return known;
		// Not written while a component reads it: the fetch starts after this read.
		queueMicrotask(() => void this.load(name));
		return { status: 'loading' };
	}

	/** Fetches an entry, unless it is known or on its way. A failure can be asked again. */
	async load(name: string): Promise<CatalogLookup> {
		const known = this.#entries.get(name);
		if (known && known.status !== 'failed') return known;
		this.#entries.set(name, { status: 'loading' });
		let result: CatalogLookup;
		try {
			result = { status: 'found', entry: await this.#api.getCatalogEntry(name) };
		} catch (error) {
			if (error instanceof ApiError && error.status === 404) result = { status: 'missing' };
			else
				result = {
					status: 'failed',
					problem: error instanceof ApiError ? error.problem : { title: 'The catalog failed', status: 0, detail: String(error) }
				};
		}
		this.#entries.set(name, result);
		return result;
	}
}
