// StatsStore owns the per-minute series behind the sparklines. A tile watches
// its integration while it is on screen: the series is fetched at once and
// then refreshed on one shared timer, a few requests at a time, so that a
// wall of tiles does not become a wall of requests.

import { SvelteMap } from 'svelte/reactivity';
import type { Api } from '../api/client.ts';
import type { StatsSeries } from '../api/types.ts';

export interface StatsStoreOptions {
	api: Pick<Api, 'stats'>;
	/** How many minutes a sparkline covers. */
	minutes?: number;
	/** How often a watched series is fetched again, in milliseconds. */
	refreshEvery?: number;
	/** How many requests run at once. */
	concurrency?: number;
	/** Whether the page is hidden; a hidden page skips its refresh. */
	hidden?: () => boolean;
}

export class StatsStore {
	// Keyed reads: a tile reruns only when its own series is replaced.
	readonly #series = new SvelteMap<string, StatsSeries>();
	readonly #watchers = new Map<string, number>();
	readonly #loading = new Set<string>();
	readonly #api: Pick<Api, 'stats'>;
	readonly #minutes: number;
	readonly #refreshEvery: number;
	readonly #concurrency: number;
	readonly #hidden: () => boolean;
	#timer?: ReturnType<typeof setInterval>;

	constructor(options: StatsStoreOptions) {
		this.#api = options.api;
		this.#minutes = options.minutes ?? 60;
		this.#refreshEvery = options.refreshEvery ?? 30_000;
		this.#concurrency = options.concurrency ?? 4;
		this.#hidden = options.hidden ?? (() => false);
	}

	/** The last series fetched for an integration, or `undefined` before the first answer. */
	get(id: string): StatsSeries | undefined {
		return this.#series.get(id);
	}

	/**
	 * Starts keeping the series of an integration fresh. Returns the function
	 * that stops it; the series fetched so far is kept for the next watcher.
	 */
	watch(id: string): () => void {
		const count = this.#watchers.get(id) ?? 0;
		this.#watchers.set(id, count + 1);
		if (count === 0) void this.#load(id);
		this.#timer ??= setInterval(() => void this.refresh(), this.#refreshEvery);

		let watching = true;
		return () => {
			if (!watching) return;
			watching = false;
			const left = (this.#watchers.get(id) ?? 1) - 1;
			if (left > 0) this.#watchers.set(id, left);
			else this.#watchers.delete(id);
			if (this.#watchers.size === 0) {
				clearInterval(this.#timer);
				this.#timer = undefined;
			}
		};
	}

	/** Fetches every watched series again. */
	async refresh(): Promise<void> {
		if (this.#hidden()) return;
		const queue = [...this.#watchers.keys()];
		const worker = async () => {
			for (let id = queue.shift(); id !== undefined; id = queue.shift()) {
				await this.#load(id);
			}
		};
		await Promise.all(Array.from({ length: Math.min(this.#concurrency, queue.length) }, worker));
	}

	/** Forgets the series of integrations that are gone. */
	retain(ids: Iterable<string>): void {
		const keep = new Set(ids);
		for (const id of [...this.#series.keys()]) {
			if (!keep.has(id)) this.#series.delete(id);
		}
	}

	async #load(id: string): Promise<void> {
		if (this.#loading.has(id)) return;
		this.#loading.add(id);
		try {
			this.#series.set(id, await this.#api.stats(id, { minutes: this.#minutes }));
		} catch {
			// The last series stays. An unreachable Factory is the banner's story,
			// and an integration that is gone loses its tile.
		} finally {
			this.#loading.delete(id);
		}
	}
}
