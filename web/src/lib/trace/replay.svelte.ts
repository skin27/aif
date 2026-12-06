// A replay as a person makes one: the corrections (for Edit and replay:
// headers set or removed, the body replaced, starting from the step's
// input), then always the dry run first, then a confirm that sends the hash
// of that dry run, then the outcome. A dry run belongs to the request it was
// made for: a correction made after it makes it stale, and nothing can be
// confirmed until a new one is made. Nothing here reads the DOM.

import { ApiError, type Api } from '../api/client.ts';
import type { Problem, ReplayReport, ReplayRequest, TraceMessage } from '../api/types.ts';
import { MASKED, editableBody, editableHeaders, headerRows } from './message.ts';

export type ReplayApi = Pick<Api, 'replayTrace'>;

/** One header in the editor: kept as it was, changed, new, or removed. */
export interface HeaderEdit {
	/** A key for the list; stable while the row lives. */
	key: number;
	name: string;
	value: string;
	/** Its value in the input; `undefined` for a header added here or one whose value is not known (masked). */
	original?: string;
	/** The input has it masked: its value is not known, it can only be removed or set anew. */
	masked: boolean;
	remove: boolean;
}

export type ReplayPhase = 'editing' | 'planning' | 'planned' | 'replaying' | 'done';

/** The most headers a correction sets, and the most it removes. */
export const MOST_HEADERS = 50;
/** The largest body a correction carries, in bytes of UTF-8. */
export const MOST_BODY_BYTES = 4 * 1024 * 1024;
/** How long the Factory waits for the outcome of a replay, in milliseconds. */
export const REPLAY_WAIT_MS = 30_000;
/**
 * Whether a name is the message's id or its metadata, which a correction
 * neither sets nor removes: `Message-Id`, `body` (replaced on its own), and
 * DIF's metadata (keys that start with `metadata.`, as DIF's
 * `message.IsMetadata` says).
 */
export function isMetadata(name: string): boolean {
	const lower = name.trim().toLowerCase();
	return lower === 'message-id' || lower === 'body' || lower.startsWith('metadata.');
}

export interface ReplayErrors {
	/** Per header row key. */
	headers: Map<number, string>;
	body?: string;
	form?: string;
}

/** What a refusal of a replay means, in words. */
export function replayRefusal(problem: Problem): string {
	switch (problem.code) {
		case 'no-dry-run':
			return 'The Factory found no matching dry run: it is older than 10 minutes, was made by someone else, or was made for other corrections. Make the dry run again; the replay is offered after it.';
		case 'incomplete':
			return 'The message at this state is not whole: the history left out a value of it, so it cannot be replayed.';
		case 'expired':
			return "The instance's history no longer holds this state: it cannot be replayed.";
		case 'instance-gone':
			return 'The instance that held this execution is gone: it cannot be replayed.';
		case 'instance-unavailable':
			return `The instance that holds this execution could not be asked now.${problem.detail ? ` ${problem.detail}` : ' Try again in a moment.'}`;
		case 'trace-timeout':
			return 'The instance did not answer in time. Try again.';
		default:
			return problem.detail ? `${problem.title}: ${problem.detail}` : problem.title;
	}
}

function problemOf(error: unknown): Problem {
	return error instanceof ApiError ? error.problem : { title: 'The replay could not be sent', status: 0, detail: String(error) };
}

export interface ReplayFlowOptions {
	api: ReplayApi;
	integration: string;
	traceId: string;
	/** The state the message is put together from. */
	state: string;
	/**
	 * The step it enters at, with the message as it was at `state`; absent,
	 * it continues after the step that made `state`. To run a step again on
	 * its input: its parent state as `state`, the step as `from`.
	 */
	from?: string;
	/** Edit and replay: corrections may be made. Plain Replay makes none. */
	edit?: boolean;
	/** The message at `state`, which the corrections start from: the step's input. */
	input?: TraceMessage;
}

export class ReplayFlow {
	readonly integration: string;
	readonly traceId: string;
	readonly state: string;
	readonly from: string | undefined;
	readonly edit: boolean;
	headers = $state<HeaderEdit[]>([]);
	/** The body that replaces the message's; `undefined` keeps it. */
	body = $state<string | undefined>(undefined);
	/** The body the input had, as text; `undefined` when it cannot be edited as text. */
	readonly originalBody: string | undefined;
	phase = $state<ReplayPhase>('editing');
	/** The dry run, and the request it was made for. */
	plan = $state.raw<{ report: ReplayReport; key: string }>();
	/** The outcome of the replay. */
	outcome = $state.raw<ReplayReport>();
	/** Why the last call was refused, in words. */
	problem = $state<string>();
	/** The code of the last refusal. */
	problemCode = $state<Problem['code']>();
	/** A check of the corrections was asked for (a dry run was tried): errors are shown from then on. */
	checked = $state(false);

	readonly #api: ReplayApi;
	#next = 0;

	constructor(options: ReplayFlowOptions) {
		this.#api = options.api;
		this.integration = options.integration;
		this.traceId = options.traceId;
		this.state = options.state;
		this.from = options.from;
		this.edit = options.edit === true;
		this.originalBody = options.input ? editableBody(options.input) : undefined;
		if (this.edit && options.input) {
			const editable = editableHeaders(options.input);
			const rows: HeaderEdit[] = [];
			for (const row of headerRows(options.input)) {
				if (row.masked) rows.push({ key: this.#next++, name: row.name, value: '', masked: true, remove: false });
				else if (row.name in editable) rows.push({ key: this.#next++, name: row.name, value: editable[row.name]!, original: editable[row.name], masked: false, remove: false });
			}
			this.headers = rows;
		}
	}

	/** Adds an empty header row; answers its key. */
	addHeader(): number {
		const key = this.#next++;
		this.headers = [...this.headers, { key, name: '', value: '', masked: false, remove: false }];
		return key;
	}

	setHeader(key: number, change: Partial<Pick<HeaderEdit, 'name' | 'value' | 'remove'>>): void {
		this.headers = this.headers.map((row) => (row.key === key ? { ...row, ...change } : row));
	}

	/** Drops a row added here; a header of the input is marked removed instead. */
	dropHeader(key: number): void {
		const row = this.headers.find((candidate) => candidate.key === key);
		if (!row) return;
		if (row.original !== undefined || row.masked) this.setHeader(key, { remove: true });
		else this.headers = this.headers.filter((candidate) => candidate.key !== key);
	}

	/** Starts replacing the body, from the input's when it is text. */
	replaceBody(): void {
		this.body = this.originalBody ?? '';
	}

	keepBody(): void {
		this.body = undefined;
	}

	/** The corrections as the contract takes them: only what differs from the input. */
	get corrections(): Pick<ReplayRequest, 'set' | 'unset' | 'body'> {
		const set: Record<string, string> = {};
		const unset: string[] = [];
		for (const row of this.headers) {
			const name = row.name.trim();
			if (!name) continue;
			if (row.remove) {
				if (row.original !== undefined || row.masked) unset.push(name);
				continue;
			}
			// A masked header kept as it is stays untouched: its value is not known here.
			if (row.masked && row.value === '') continue;
			if (row.original !== undefined && row.value === row.original) continue;
			set[name] = row.value;
		}
		const out: Pick<ReplayRequest, 'set' | 'unset' | 'body'> = {};
		if (Object.keys(set).length > 0) out.set = set;
		if (unset.length > 0) out.unset = unset;
		if (this.body !== undefined) out.body = this.body;
		return out;
	}

	/** Whether any correction is made. */
	get corrected(): boolean {
		const corrections = this.corrections;
		return corrections.set !== undefined || corrections.unset !== undefined || corrections.body !== undefined;
	}

	/** What is wrong with the corrections; empty when nothing is. */
	get errors(): ReplayErrors {
		const errors: ReplayErrors = { headers: new Map() };
		const names = new Map<string, number>();
		const removed = new Set(this.headers.filter((row) => row.remove).map((row) => row.name.trim().toLowerCase()));
		const set = this.corrections.set ?? {};
		for (const row of this.headers) {
			const name = row.name.trim();
			if (row.remove) {
				if (isMetadata(name)) errors.headers.set(row.key, `${name} is the message's id or metadata: a correction does not remove it.`);
				continue;
			}
			if (!name) {
				if (row.value !== '') errors.headers.set(row.key, 'A header needs a name.');
				continue;
			}
			if (isMetadata(name)) errors.headers.set(row.key, `${name} is the message's id or metadata: a correction does not set it.`);
			else if (row.value === MASKED) errors.headers.set(row.key, `${MASKED} is not a value: type the real value, or remove the header.`);
			else if (removed.has(name.toLowerCase()) && name in set) errors.headers.set(row.key, `${name} is removed above and set here: keep one of the two.`);
			else if (names.has(name.toLowerCase())) errors.headers.set(row.key, `${name} is listed twice.`);
			else if (row.value.length > 65_536) errors.headers.set(row.key, 'A value is at most 64 KiB.');
			names.set(name.toLowerCase(), row.key);
		}
		const corrections = this.corrections;
		if (Object.keys(corrections.set ?? {}).length > MOST_HEADERS) errors.form = `At most ${MOST_HEADERS} headers can be set.`;
		if ((corrections.unset?.length ?? 0) > MOST_HEADERS) errors.form = `At most ${MOST_HEADERS} headers can be removed.`;
		if (this.body !== undefined && new TextEncoder().encode(this.body).length > MOST_BODY_BYTES) errors.body = 'A body is at most 4 MiB.';
		return errors;
	}

	get valid(): boolean {
		const errors = this.errors;
		return errors.headers.size === 0 && !errors.body && !errors.form;
	}

	/** The request, without `dryRun`: what a dry run is made for. */
	request(): Omit<ReplayRequest, 'dryRun'> {
		// How long the outcome is waited for: the contract's default, said.
		const request: Omit<ReplayRequest, 'dryRun'> = { state: this.state, timeoutMs: REPLAY_WAIT_MS };
		if (this.from) request.from = this.from;
		return { ...request, ...(this.edit ? this.corrections : {}) };
	}

	#key(): string {
		return JSON.stringify(this.request());
	}

	/** Whether the dry run shown was made for the request as it is now. */
	get planFresh(): boolean {
		return this.plan !== undefined && this.plan.key === this.#key();
	}

	/**
	 * Whether the replay may be confirmed: a dry run of exactly this request
	 * was made, and it did not say the message cannot be replayed.
	 */
	get canConfirm(): boolean {
		const item = this.plan?.report.item;
		return this.planFresh && !item?.error && !item?.skipped && this.phase === 'planned';
	}

	/** Why the replay is not offered after the dry run shown, when it is not; `undefined` when it is. */
	get refusal(): string | undefined {
		const item = this.plan?.report.item;
		if (!item) return 'Make the dry run first.';
		if (!this.planFresh) return 'The corrections changed after the dry run: make it again.';
		if (item.error) return `It cannot be replayed: ${item.error}`;
		if (item.skipped) return `It is not replayed: ${item.skipped}`;
		return undefined;
	}

	/** Makes the dry run of the request as it is now. */
	async dryRun(): Promise<boolean> {
		this.checked = true;
		if (!this.valid || this.phase === 'planning' || this.phase === 'replaying') return false;
		const key = this.#key();
		const request = this.request();
		this.phase = 'planning';
		this.problem = undefined;
		this.problemCode = undefined;
		this.outcome = undefined;
		try {
			const report = await this.#api.replayTrace(this.integration, this.traceId, { ...request, dryRun: true });
			this.plan = { report, key };
			this.phase = 'planned';
			return true;
		} catch (error) {
			const problem = problemOf(error);
			this.problem = replayRefusal(problem);
			this.problemCode = problem.code;
			this.phase = 'editing';
			return false;
		}
	}

	/** Replays what the dry run planned, sending its hash. Not without a fresh dry run. */
	async confirm(): Promise<boolean> {
		if (!this.canConfirm || !this.plan) return false;
		const plan = this.plan;
		this.phase = 'replaying';
		this.problem = undefined;
		this.problemCode = undefined;
		try {
			const report = await this.#api.replayTrace(this.integration, this.traceId, {
				...this.request(),
				dryRun: false,
				dryRunHash: plan.report.hash
			});
			this.outcome = report;
			this.phase = 'done';
			return true;
		} catch (error) {
			const problem = problemOf(error);
			this.problem = replayRefusal(problem);
			this.problemCode = problem.code;
			// Without a matching dry run the plan is no good: a new one is needed.
			if (problem.code === 'no-dry-run') this.plan = undefined;
			this.phase = this.plan ? 'planned' : 'editing';
			return false;
		}
	}

	/** Back to the corrections after an outcome, for another replay. */
	again(): void {
		this.outcome = undefined;
		this.plan = undefined;
		this.phase = 'editing';
	}
}

/** What a replay came to, in words. */
export function outcomeSentence(report: ReplayReport): string {
	const item = report.item;
	switch (item.outcome) {
		case 'completed':
			return `Replayed: it completed${item.steps !== undefined ? ` after ${item.steps} ${item.steps === 1 ? 'step' : 'steps'}` : ''}.`;
		case 'handled':
			return 'Replayed: a step failed again, and an error route handled it.';
		case 'failed':
			return 'Replayed, and it failed again.';
		case 'pending':
			return 'Replayed: no outcome yet within the time waited. It goes on in the runtime.';
		default:
			return item.error ? `Not replayed: ${item.error}` : item.skipped ? `Not replayed: ${item.skipped}` : 'Replayed.';
	}
}

/** Where a replay enters the flow, in words. */
export function entrySentence(item: ReplayReport['item']): string {
	if (!item.step) return `It continues in flow ${item.flow} after the step that made the state.`;
	return item.after ? `It continues in flow ${item.flow} after step ${item.step}.` : `It enters flow ${item.flow} at step ${item.step}.`;
}
