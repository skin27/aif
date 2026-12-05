// StatsStore owns the per-minute series behind the sparklines. A tile watches
// its integration while it is on screen: the series is fetched at once and
// then refreshed on one shared timer, a few requests at a time, so that a
// wall of tiles does not become a wall of requests. The sidebar of the design
// view watches an integration, or one of its flows, the same way.

import { SvelteMap } from 'svelte/reactivity';
import type { Api } from '../api/client.ts';
import type { StatsSeries } from '../api/types.ts';

/** The key of a series: an integration id (a DNS label, never with a `/`), or `id/flow`. */
function keyOf(id: string, flow?: string): string {
	return flow === undefined ? id : `${id}/${flow}`;
}

function parts(key: string): { id: string; flow?: string } {
	const slash = key.indexOf('/');
	return slash < 0 ? { id: key } : { id: key.slice(0, slash), flow: key.slice(slash + 1) };
}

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

	/** The last series fetched for an integration (or a flow of it), or `undefined` before the first answer. */
	get(id: string, flow?: string): StatsSeries | undefined {
		return this.#series.get(keyOf(id, flow));
	}

	/**
	 * Starts keeping the series of an integration fresh. Returns the function
	 * that stops it; the series fetched so far is kept for the next watcher.
	 */
	watch(id: string, flow?: string): () => void {
		const key = keyOf(id, flow);
		const count = this.#watchers.get(key) ?? 0;
		this.#watchers.set(key, count + 1);
		if (count === 0) void this.#load(key);
		this.#timer ??= setInterval(() => void this.refresh(), this.#refreshEvery);

		let watching = true;
		return () => {
			if (!watching) return;
			watching = false;
			const left = (this.#watchers.get(key) ?? 1) - 1;
			if (left > 0) this.#watchers.set(key, left);
			else this.#watchers.delete(key);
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
		for (const key of [...this.#series.keys()]) {
			if (!keep.has(parts(key).id)) this.#series.delete(key);
		}
	}

	async #load(key: string): Promise<void> {
		if (this.#loading.has(key)) return;
		this.#loading.add(key);
		const { id, flow } = parts(key);
		try {
			const query = flow === undefined ? { minutes: this.#minutes } : { minutes: this.#minutes, flow };
			this.#series.set(key, await this.#api.stats(id, query));
		} catch {
			// The last series stays. An unreachable Factory is the banner's story,
			// and an integration that is gone loses its tile.
		} finally {
			this.#loading.delete(key);
		}
	}
}
