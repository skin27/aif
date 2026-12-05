// IntegrationStore owns what the design view knows of one integration, apart
// from its draft: its detail (with the live counts of its flows), its
// versions, and the versions fetched whole (source and graph), which never
// change once made. The detail is fetched again when the event stream says
// the integration changed, at most once a second.

import { SvelteMap } from 'svelte/reactivity';
import { ApiError, type Api } from '../api/client.ts';
import type { IntegrationDetail, Problem, VersionDetail, VersionSummary } from '../api/types.ts';

type IntegrationApi = Pick<Api, 'getIntegration' | 'listVersions' | 'getVersion' | 'deploy'>;

export interface IntegrationStoreOptions {
	/** The shortest time between two fetches of the detail, in milliseconds. */
	refreshEvery?: number;
}

function problemOf(error: unknown, title: string): Problem {
	return error instanceof ApiError ? error.problem : { title, status: 0, detail: String(error) };
}

export class IntegrationStore {
	readonly id: string;
	detail = $state.raw<IntegrationDetail>();
	versions = $state.raw<VersionSummary[]>([]);
	/** Whether the versions were fetched at least once. */
	loaded = $state(false);
	/** Why the integration could not be read; 404 when there is none of that id. */
	problem = $state.raw<Problem>();
	/** The version a deploy is running for. */
	deploying = $state<number>();

	readonly #versions = new SvelteMap<number, VersionDetail>();
	readonly #versionProblems = new SvelteMap<number, Problem>();
	readonly #loadingVersions = new Set<number>();
	readonly #api: IntegrationApi;
	readonly #refreshEvery: number;
	#lastRefresh = 0;
	#refreshTimer?: ReturnType<typeof setTimeout>;
	#refreshing = false;
	#again = false;
	#closed = false;

	constructor(id: string, api: IntegrationApi, options: IntegrationStoreOptions = {}) {
		this.id = id;
		this.#api = api;
		this.#refreshEvery = options.refreshEvery ?? 1000;
	}

	/** The number of the newest version, from the versions or the detail. */
	get latest(): number | undefined {
		return this.versions[0]?.number ?? this.detail?.latestVersion;
	}

	/** The number of the deployed version. */
	get deployed(): number | undefined {
		return this.versions.find((version) => version.deployed)?.number ?? this.detail?.version;
	}

	/** Fetches the detail and the versions. */
	async load(): Promise<void> {
		await Promise.all([this.refreshDetail(), this.loadVersions()]);
	}

	async loadVersions(): Promise<void> {
		try {
			const { versions } = await this.#api.listVersions(this.id);
			if (this.#closed) return;
			this.versions = [...versions].sort((a, b) => b.number - a.number);
			this.loaded = true;
		} catch (error) {
			if (!this.#closed) this.problem = problemOf(error, 'The versions cannot be read');
		}
	}

	/** A version with its source and graph; fetched the first time it is asked for. */
	version(number: number): VersionDetail | undefined {
		const known = this.#versions.get(number);
		if (!known && !this.#loadingVersions.has(number) && !this.#versionProblems.has(number)) {
			queueMicrotask(() => void this.loadVersion(number));
		}
		return known;
	}

	versionProblem(number: number): Problem | undefined {
		return this.#versionProblems.get(number);
	}

	async loadVersion(number: number): Promise<VersionDetail | undefined> {
		const known = this.#versions.get(number);
		if (known || this.#loadingVersions.has(number)) return known;
		this.#loadingVersions.add(number);
		try {
			const version = await this.#api.getVersion(this.id, number);
			this.#versions.set(number, version);
			this.#versionProblems.delete(number);
			return version;
		} catch (error) {
			this.#versionProblems.set(number, problemOf(error, 'The version cannot be read'));
			return undefined;
		} finally {
			this.#loadingVersions.delete(number);
		}
	}

	/** Takes a version that is known whole already, such as the answer of a save. */
	remember(version: VersionDetail): void {
		this.#versions.set(version.number, version);
	}

	/**
	 * Fetches the detail again: at once when the last fetch is a second old,
	 * else once at the end of that second. One request at a time.
	 */
	refreshDetail(): Promise<void> {
		if (this.#closed) return Promise.resolve();
		const wait = this.#lastRefresh + this.#refreshEvery - Date.now();
		if (this.#refreshing || wait > 0) {
			if (this.#refreshing) this.#again = true;
			else this.#refreshTimer ??= setTimeout(() => {
				this.#refreshTimer = undefined;
				void this.refreshDetail();
			}, wait);
			return Promise.resolve();
		}
		return this.#fetchDetail();
	}

	async #fetchDetail(): Promise<void> {
		this.#refreshing = true;
		this.#lastRefresh = Date.now();
		try {
			const detail = await this.#api.getIntegration(this.id);
			if (this.#closed) return;
			this.detail = detail;
			this.problem = undefined;
		} catch (error) {
			if (!this.#closed) this.problem = problemOf(error, 'The integration cannot be read');
		} finally {
			this.#refreshing = false;
			if (this.#again && !this.#closed) {
				this.#again = false;
				void this.refreshDetail();
			}
		}
	}

	/** Deploys a version. Answers the problem when it did not work. */
	async deploy(version: number): Promise<Problem | undefined> {
		if (this.deploying !== undefined) return { title: 'A deploy is running', status: 0 };
		this.deploying = version;
		try {
			await this.#api.deploy(this.id, { version });
			await Promise.all([this.loadVersions(), this.#fetchDetail()]);
			return undefined;
		} catch (error) {
			return problemOf(error, 'The deploy failed');
		} finally {
			this.deploying = undefined;
		}
	}

	/** Stops every timer; answers that arrive later change nothing. */
	close(): void {
		this.#closed = true;
		clearTimeout(this.#refreshTimer);
		this.#refreshTimer = undefined;
	}
}
