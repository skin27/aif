// InstancesStore owns the instances the main view knows: those of the
// integrations whose rollout is under way, so that a tile can say how many
// instances of the new version are ready. A summary says how many are ready,
// not of which version; only the detail of an integration lists its
// instances with their versions.
//
// The grid says which integrations to follow, each with the time its summary
// last changed: the detail is read again whenever that changes, at most once
// a second per integration and one request at a time for each. An
// integration no longer followed is forgotten. A read that fails keeps what
// was read before: a tile then says the versions without the count.

import { SvelteMap } from 'svelte/reactivity';
import type { Api } from '../api/client.ts';
import type { Instance } from '../api/types.ts';

export interface InstancesStoreOptions {
	api: Pick<Api, 'getIntegration'>;
	/** The shortest time between two reads of one integration, in milliseconds. */
	refreshEvery?: number;
}

/** What to follow: an integration, and when its summary last changed. */
export interface Followed {
	id: string;
	updatedAt: string;
}

interface Entry {
	/** The `updatedAt` the last read was asked for. */
	asked?: string;
	/** The `updatedAt` to read for next. */
	wanted: string;
	last: number;
	loading: boolean;
	timer?: ReturnType<typeof setTimeout>;
}

export class InstancesStore {
	readonly #instances = new SvelteMap<string, Instance[]>();
	readonly #entries = new Map<string, Entry>();
	readonly #api: Pick<Api, 'getIntegration'>;
	readonly #refreshEvery: number;

	constructor(options: InstancesStoreOptions) {
		this.#api = options.api;
		this.#refreshEvery = options.refreshEvery ?? 1000;
	}

	/** The instances last read for an integration; `undefined` before the first answer or when it is not followed. */
	get(id: string): Instance[] | undefined {
		return this.#instances.get(id);
	}

	/** Follows exactly these integrations from now on. */
	follow(followed: readonly Followed[]): void {
		const keep = new Set(followed.map((item) => item.id));
		for (const [id, entry] of this.#entries) {
			if (keep.has(id)) continue;
			clearTimeout(entry.timer);
			this.#entries.delete(id);
			this.#instances.delete(id);
		}
		for (const { id, updatedAt } of followed) {
			let entry = this.#entries.get(id);
			if (!entry) {
				entry = { wanted: updatedAt, last: 0, loading: false };
				this.#entries.set(id, entry);
			}
			entry.wanted = updatedAt;
			if (entry.asked !== updatedAt) this.#schedule(id, entry);
		}
	}

	/** Forgets everything and stops every timer. */
	close(): void {
		this.follow([]);
	}

	#schedule(id: string, entry: Entry): void {
		if (entry.loading || entry.timer) return;
		const wait = entry.last + this.#refreshEvery - Date.now();
		if (wait > 0) {
			entry.timer = setTimeout(() => {
				entry.timer = undefined;
				if (this.#entries.get(id) === entry) this.#schedule(id, entry);
			}, wait);
			return;
		}
		void this.#read(id, entry);
	}

	async #read(id: string, entry: Entry): Promise<void> {
		entry.loading = true;
		entry.last = Date.now();
		entry.asked = entry.wanted;
		try {
			const detail = await this.#api.getIntegration(id);
			if (this.#entries.get(id) === entry) this.#instances.set(id, Array.isArray(detail.instances) ? detail.instances : []);
		} catch {
			// What was read before stays; the next change of the summary tries again.
		} finally {
			entry.loading = false;
			if (this.#entries.get(id) === entry && entry.asked !== entry.wanted) this.#schedule(id, entry);
		}
	}
}
