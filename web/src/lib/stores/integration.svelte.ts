// IntegrationStore owns what the design view knows of one integration, apart
// from its draft: its detail (with the live counts of its flows), its
// versions, and the versions fetched whole (source and graph), which never
// change once made. The detail is fetched again when the event stream says
// the integration changed, at most once a second. A read of the versions or
// of a version that failed (a workbench that is down answers 503) is tried
// again by itself after a growing wait, on `retryFailed` once that wait is
// over (the page calls it on stream events), and at once on `retry`.

import { SvelteMap } from 'svelte/reactivity';
import { ApiError, type Api } from '../api/client.ts';
import type { AutoscaleSettings, IntegrationDetail, Problem, TracingProfile, VersionDetail, VersionSummary } from '../api/types.ts';
import { backoff } from '../problem.ts';

type IntegrationApi = Pick<Api, 'getIntegration' | 'listVersions' | 'getVersion' | 'deploy'> &
	Partial<Pick<Api, 'setScaling' | 'setTracing'>>;

export interface IntegrationStoreOptions {
	/** The shortest time between two fetches of the detail, in milliseconds. */
	refreshEvery?: number;
	/** The first and the longest wait before a failed read is tried again, in milliseconds. */
	retry?: { first: number; longest: number };
}

/** A read that failed: how often in a row, when it may be tried again, and its timer. */
interface Failure {
	problem: Problem;
	attempts: number;
	again: number;
	timer?: ReturnType<typeof setTimeout>;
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
	/** Why the versions could not be read; they are tried again by themselves. */
	versionsProblem = $state.raw<Problem>();
	/** The version a deploy is running for. */
	deploying = $state<number>();
	/** Whether new bounds of scaling are on their way. */
	settingScaling = $state(false);
	/** Whether a new trace profile is on its way. */
	settingTracing = $state(false);

	readonly #versions = new SvelteMap<number, VersionDetail>();
	readonly #versionProblems = new SvelteMap<number, Problem>();
	readonly #versionFailures = new Map<number, Failure>();
	#versionsFailure?: Failure;
	readonly #loadingVersions = new Set<number>();
	#loadingList = false;
	readonly #api: IntegrationApi;
	readonly #refreshEvery: number;
	readonly #retry: { first: number; longest: number };
	#lastRefresh = 0;
	#refreshTimer?: ReturnType<typeof setTimeout>;
	#refreshing = false;
	#again = false;
	#closed = false;

	constructor(id: string, api: IntegrationApi, options: IntegrationStoreOptions = {}) {
		this.id = id;
		this.#api = api;
		this.#refreshEvery = options.refreshEvery ?? 1000;
		this.#retry = options.retry ?? { first: 1000, longest: 15_000 };
	}

	/** Records a failed read and plans its next try. */
	#failed(previous: Failure | undefined, problem: Problem, again: () => void): Failure {
		clearTimeout(previous?.timer);
		const attempts = (previous?.attempts ?? 0) + 1;
		const wait = backoff(attempts, this.#retry.first, this.#retry.longest);
		const failure: Failure = { problem, attempts, again: Date.now() + wait };
		// A missing integration or version does not come back by waiting.
		if (problem.status !== 404) {
			failure.timer = setTimeout(() => {
				failure.timer = undefined;
				failure.again = 0;
				if (!this.#closed) again();
			}, wait);
		}
		return failure;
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
		if (this.#loadingList) return;
		this.#loadingList = true;
		try {
			const { versions } = await this.#api.listVersions(this.id);
			if (this.#closed) return;
			this.versions = [...versions].sort((a, b) => b.number - a.number);
			this.loaded = true;
			clearTimeout(this.#versionsFailure?.timer);
			this.#versionsFailure = undefined;
			this.versionsProblem = undefined;
		} catch (error) {
			if (this.#closed) return;
			const problem = problemOf(error, 'The versions cannot be read');
			this.#versionsFailure = this.#failed(this.#versionsFailure, problem, () => void this.loadVersions());
			this.versionsProblem = problem;
		} finally {
			this.#loadingList = false;
		}
	}

	/** A version with its source and graph; fetched the first time it is asked for, and again after a failure. */
	version(number: number): VersionDetail | undefined {
		const known = this.#versions.get(number);
		if (!known && !this.#loadingVersions.has(number)) {
			const failure = this.#versionFailures.get(number);
			if (!failure || Date.now() >= failure.again) queueMicrotask(() => void this.loadVersion(number));
		}
		return known;
	}

	/** Tries every failed read again whose wait is over: on a sign of life, such as a stream event. */
	retryFailed(): void {
		const now = Date.now();
		if (this.#versionsFailure && now >= this.#versionsFailure.again) void this.loadVersions();
		for (const [number, failure] of this.#versionFailures) {
			if (now >= failure.again && failure.problem.status !== 404) void this.loadVersion(number);
		}
	}

	/** Tries every failed read again at once. */
	async retry(): Promise<void> {
		const reads: Promise<unknown>[] = [];
		if (this.problem && this.problem.status !== 404) reads.push(this.#fetchDetail());
		if (this.#versionsFailure || !this.loaded) reads.push(this.loadVersions());
		for (const number of this.#versionFailures.keys()) reads.push(this.loadVersion(number));
		await Promise.all(reads);
	}

	/** A version already read whole, without reading it. */
	known(number: number): VersionDetail | undefined {
		return this.#versions.get(number);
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
			clearTimeout(this.#versionFailures.get(number)?.timer);
			this.#versionFailures.delete(number);
			return version;
		} catch (error) {
			if (this.#closed) return undefined;
			const problem = problemOf(error, 'The version cannot be read');
			this.#versionFailures.set(
				number,
				this.#failed(this.#versionFailures.get(number), problem, () => void this.loadVersion(number))
			);
			this.#versionProblems.set(number, problem);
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

	/**
	 * Sets the bounds of scaling. Answers the problem when it did not work,
	 * with its code (`singleton`, `out-of-bounds`) and detail, so that the form
	 * can say it at the field that caused it.
	 */
	async setScaling(minReplicas: number, maxReplicas: number, autoscale?: AutoscaleSettings): Promise<Problem | undefined> {
		if (!this.#api.setScaling) return { title: 'Scaling cannot be set here', status: 0 };
		if (this.settingScaling) return { title: 'New bounds are being set', status: 0 };
		this.settingScaling = true;
		try {
			// Without `autoscale`, autoscaling stays as it is.
			const body = autoscale ? { minReplicas, maxReplicas, autoscale } : { minReplicas, maxReplicas };
			const answer = await this.#api.setScaling(this.id, body);
			// The answer is the integration as it is now: taken at once, so that
			// nothing shows the old bounds while the detail is read again.
			if (this.detail && answer && typeof answer === 'object') this.detail = { ...this.detail, ...answer };
			await this.#fetchDetail();
			return undefined;
		} catch (error) {
			return problemOf(error, 'The bounds were not set');
		} finally {
			this.settingScaling = false;
		}
	}

	/**
	 * Sets the trace profile: every runtime is restarted with it. Answers the
	 * problem when it did not work.
	 */
	async setTracing(profile: TracingProfile): Promise<Problem | undefined> {
		if (!this.#api.setTracing) return { title: 'The trace profile cannot be set here', status: 0 };
		if (this.settingTracing) return { title: 'A trace profile is being set', status: 0 };
		this.settingTracing = true;
		try {
			const tracing = await this.#api.setTracing(this.id, { profile });
			if (this.detail && !this.#closed) this.detail = { ...this.detail, tracing };
			await this.#fetchDetail();
			return undefined;
		} catch (error) {
			return problemOf(error, 'The trace profile was not set');
		} finally {
			this.settingTracing = false;
		}
	}

	/** Stops every timer; answers that arrive later change nothing. */
	close(): void {
		this.#closed = true;
		clearTimeout(this.#refreshTimer);
		this.#refreshTimer = undefined;
		clearTimeout(this.#versionsFailure?.timer);
		for (const failure of this.#versionFailures.values()) clearTimeout(failure.timer);
	}
}
