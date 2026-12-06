// SentinelStore owns the sentinel as this page sees it: whether it runs on
// its schedule and how often, whether a run runs now, when it ran last and
// runs next, and what its last run did. It is read on load and after every
// reconnect of the fleet stream (nothing is replayed), and kept current by
// the stream's `sentinel.updated`, which the Factory sends whenever a run
// starts or ends or the settings change. "Run now" and the settings answer
// the status as it is then.

import { ApiError, type Api } from '../api/client.ts';
import type { Problem, SentinelStatus } from '../api/types.ts';

type SentinelApi = Pick<Api, 'getSentinel' | 'setSentinel' | 'runSentinel'>;

/** The part of FleetStore this store listens to. */
export interface SentinelStream {
	subscribe(type: string, handler: (data: object) => void): () => void;
}

function problemOf(error: unknown, title: string): Problem {
	return error instanceof ApiError ? error.problem : { title, status: 0, detail: String(error) };
}

function isStatus(value: object): value is SentinelStatus {
	const status = value as Partial<SentinelStatus>;
	return typeof status.enabled === 'boolean' && typeof status.running === 'boolean' && typeof status.intervalMinutes === 'number';
}

/** The interval as typed, or what is wrong with it. */
export function validateInterval(text: string): { value?: number; error?: string } {
	const trimmed = text.trim();
	if (!/^\d+$/.test(trimmed) || Number(trimmed) < 5 || Number(trimmed) > 1440) {
		return { error: 'The interval is a whole number of minutes from 5 to 1440.' };
	}
	return { value: Number(trimmed) };
}

export const SENTINEL_RESULT_LABEL: Record<NonNullable<SentinelStatus['lastOutcome']>['result'], string> = {
	triaged: 'Triaged',
	idle: 'Nothing to look at',
	unavailable: 'The assistant was not available',
	failed: 'Failed'
};

export class SentinelStore {
	status = $state.raw<SentinelStatus>();
	/** Why the status could not be read. */
	problem = $state.raw<Problem>();
	/** Why the last Run now or save did not work. */
	actionProblem = $state.raw<Problem>();
	/** A Run now is on its way. */
	starting = $state(false);
	/** New settings are on their way. */
	saving = $state(false);

	readonly #api: SentinelApi;

	constructor(api: SentinelApi) {
		this.#api = api;
	}

	/** Listens to the fleet stream; answers a function that stops it. */
	connect(stream: SentinelStream): () => void {
		const stops = [
			stream.subscribe('sentinel.updated', (data) => {
				if (isStatus(data)) this.take(data);
			}),
			// A (re)connection: what happened meanwhile was not told.
			stream.subscribe('fleet.snapshot', () => void this.load())
		];
		return () => stops.forEach((stop) => stop());
	}

	async load(): Promise<void> {
		try {
			this.take(await this.#api.getSentinel());
			this.problem = undefined;
		} catch (error) {
			this.problem = problemOf(error, 'The sentinel cannot be read');
		}
	}

	take(status: SentinelStatus): void {
		this.status = status;
	}

	/** Starts a run now. A run that runs already is not started twice: the answer says so. */
	async run(): Promise<void> {
		if (this.starting) return;
		this.starting = true;
		this.actionProblem = undefined;
		try {
			this.take(await this.#api.runSentinel());
		} catch (error) {
			this.actionProblem = problemOf(error, 'The sentinel did not start');
		} finally {
			this.starting = false;
		}
	}

	/** Turns the sentinel on or off and sets its interval. Answers the problem when it did not work. */
	async save(enabled: boolean, intervalMinutes: number): Promise<Problem | undefined> {
		if (this.saving) return { title: 'Settings are being saved', status: 0 };
		this.saving = true;
		this.actionProblem = undefined;
		try {
			this.take(await this.#api.setSentinel({ enabled, intervalMinutes }));
			return undefined;
		} catch (error) {
			const problem = problemOf(error, 'The settings were not saved');
			this.actionProblem = problem;
			return problem;
		} finally {
			this.saving = false;
		}
	}

	dismissProblem(): void {
		this.actionProblem = undefined;
	}
}
