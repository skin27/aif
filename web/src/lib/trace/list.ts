// The execution list of Trace mode, as pure functions: the words for a
// status and for an instance that did not answer, the filter, and how what
// `GET /traces` answered and what the live stream sends are merged into one
// list, newest first, keyed by id, with the gaps the stream told of kept
// where they happened. Tested without a browser.

import type { Problem, TraceGap, TraceInstanceStatus, TraceStatus, TraceSummary } from '../api/types.ts';

export const TRACE_STATUSES = ['failed', 'handled', 'rolled_back', 'rollback_failed', 'completed'] as const satisfies readonly TraceStatus[];

export const STATUS_LABEL: Record<TraceStatus, string> = {
	completed: 'Completed',
	handled: 'Handled',
	failed: 'Failed',
	rolled_back: 'Rolled back',
	rollback_failed: 'Rollback failed'
};

/** What a status means, for the hover and for a screen reader. */
export const STATUS_MEANING: Record<TraceStatus, string> = {
	completed: 'It went through to the end.',
	handled: 'A step failed and an error route handled it.',
	failed: 'A step failed and nothing handled it.',
	rolled_back: 'It failed and was rolled back.',
	rollback_failed: 'It failed, and so did its rollback.'
};

/** Whether a status is one a person looks at first: something failed. */
export function isBad(status: TraceStatus | undefined): boolean {
	return status === 'failed' || status === 'rollback_failed' || status === 'handled' || status === 'rolled_back';
}

export const INSTANCE_REASON: Record<NonNullable<TraceInstanceStatus['reason']>, string> = {
	'no-history': 'keeps no history (its trace profile records nothing here)',
	unreachable: 'could not be reached',
	timeout: 'did not answer within 5 seconds'
};

/** One instance that did not answer, in a sentence. */
export function instanceSentence(status: TraceInstanceStatus): string {
	const why = status.reason ? INSTANCE_REASON[status.reason] : 'did not answer';
	return `Instance ${status.instance} ${why}.`;
}

/**
 * The instances that did not answer, as the list says them. An instance
 * that keeps no history because the trace profile records nothing (off),
 * or only marked flows (marked), did not fail to answer: the profile
 * explains it, in one note.
 */
export function silentOf(
	instances: readonly TraceInstanceStatus[],
	profile: 'off' | 'marked' | 'all' | undefined
): { unexplained: TraceInstanceStatus[]; note?: string } {
	const silent = instances.filter((instance) => !instance.answered);
	const explained = profile === 'off' || profile === 'marked';
	const unexplained = explained ? silent.filter((instance) => instance.reason !== 'no-history') : silent;
	if (!explained || unexplained.length === silent.length) return { unexplained };
	return {
		unexplained,
		note:
			profile === 'off'
				? 'Tracing is off for this integration: its instances record nothing. Change the trace profile in the Config tab of Design mode.'
				: 'Tracing records only the flows marked history: true. An instance whose flows are not marked keeps no history.'
	};
}

export const GAP_REASON: Record<TraceGap['reason'], string> = {
	expired: 'its history dropped some executions before they were read',
	replaced: 'the instance is gone or new',
	behind: 'it records faster than the live list can follow, so the list skipped ahead'
};

/** The filter of the list. Every field is optional; `message` is a `Message-Id`. */
export interface TraceFilter {
	status?: TraceStatus;
	flow?: string;
	step?: string;
	message?: string;
}

/** The filter without its empty fields, trimmed: what is sent and compared. */
export function cleanFilter(filter: TraceFilter): TraceFilter {
	const out: TraceFilter = {};
	if (filter.status) out.status = filter.status;
	const flow = filter.flow?.trim();
	if (flow) out.flow = flow;
	const step = filter.step?.trim();
	if (step) out.step = step;
	const message = filter.message?.trim();
	if (message) out.message = message.slice(0, 200);
	return out;
}

export function sameFilter(a: TraceFilter, b: TraceFilter): boolean {
	const x = cleanFilter(a);
	const y = cleanFilter(b);
	return x.status === y.status && x.flow === y.flow && x.step === y.step && x.message === y.message;
}

export function filterActive(filter: TraceFilter): boolean {
	return Object.keys(cleanFilter(filter)).length > 0;
}

/**
 * Whether a summary from the stream belongs in the list as filtered. The
 * stream filters by flow, step and status itself; the message id is matched
 * here. A step is matched by the failed step when that is all a summary
 * tells: an execution that passed the step without failing there cannot be
 * told from a summary, so the stream's own filter is trusted for it.
 */
export function matchesFilter(trace: TraceSummary, filter: TraceFilter): boolean {
	const clean = cleanFilter(filter);
	if (clean.status && trace.status !== clean.status) return false;
	if (clean.flow && trace.flow !== clean.flow && !trace.failedAt?.startsWith(`${clean.flow}/`)) return false;
	if (clean.message && trace.messageId !== clean.message) return false;
	return true;
}

/** A row of the list: an execution, or a gap the stream told of. */
export type TraceRow =
	| { kind: 'trace'; key: string; trace: TraceSummary }
	| { kind: 'gap'; key: string; gap: TraceGap; at: string };

/** When an execution ended, as a number for sorting; 0 when it cannot be read. */
function endOf(trace: TraceSummary): number {
	const time = Date.parse(trace.endedAt);
	return Number.isNaN(time) ? 0 : time;
}

/** Newest first, by the time it ended; then by id, so that the order is stable. */
export function newestFirst(a: TraceSummary, b: TraceSummary): number {
	return endOf(b) - endOf(a) || (a.id < b.id ? 1 : a.id > b.id ? -1 : 0);
}

/**
 * The rows after a read of the list: its executions, newest first, merged
 * with the rows already there (what the stream sent while the read ran
 * stays, and so do its gaps). An execution known twice is kept once, as the
 * newest answer says it.
 */
export function mergeList(rows: readonly TraceRow[], traces: readonly TraceSummary[], limit = 500): TraceRow[] {
	const byId = new Map<string, TraceSummary>();
	for (const row of rows) if (row.kind === 'trace') byId.set(row.trace.id, row.trace);
	for (const trace of traces) byId.set(trace.id, trace);
	const sorted = [...byId.values()].sort(newestFirst);
	// Gaps stay in front of what was there before them: just before the newest execution older than the gap.
	const gaps = rows.filter((row): row is Extract<TraceRow, { kind: 'gap' }> => row.kind === 'gap');
	const out: TraceRow[] = sorted.map((trace) => ({ kind: 'trace', key: `t:${trace.id}`, trace }));
	for (const gap of gaps) {
		const at = Date.parse(gap.at);
		const index = out.findIndex((row) => row.kind === 'trace' && endOf(row.trace) < at);
		if (index < 0) out.push(gap);
		else out.splice(index, 0, gap);
	}
	return out.slice(0, limit);
}

/**
 * The rows after an execution the stream sent: in its place by time, or
 * replacing the one of its id. Answers the rows unchanged when it does not
 * match the filter.
 */
export function appendTrace(rows: readonly TraceRow[], trace: TraceSummary, filter: TraceFilter, limit = 500): TraceRow[] {
	if (!matchesFilter(trace, filter)) return [...rows];
	const known = rows.findIndex((row) => row.kind === 'trace' && row.trace.id === trace.id);
	if (known >= 0) {
		const out = [...rows];
		out[known] = { kind: 'trace', key: `t:${trace.id}`, trace };
		return out;
	}
	const row: TraceRow = { kind: 'trace', key: `t:${trace.id}`, trace };
	// What the stream sends after a gap came after it: it never goes below one.
	const index = rows.findIndex((other) => other.kind === 'gap' || newestFirst(trace, other.trace) < 0);
	const out = [...rows];
	if (index < 0) out.push(row);
	else out.splice(index, 0, row);
	return out.slice(0, limit);
}

/** The rows after a gap the stream told of: at the top, where it happened. */
export function appendGap(rows: readonly TraceRow[], gap: TraceGap, at: string, sequence: number): TraceRow[] {
	return [{ kind: 'gap', key: `g:${sequence}`, gap, at }, ...rows];
}

/** A gap in words. */
export function gapSentence(gap: TraceGap): string {
	return `Some executions of instance ${gap.instance} may be missing here: ${GAP_REASON[gap.reason]}.`;
}

/**
 * What cannot be had, as a state and not as an error. `searching` is a
 * search that did not finish in time (try again, or narrow it).
 */
export type TraceProblemKind =
	| 'expired'
	| 'instance-gone'
	| 'searching'
	| 'instance-unavailable'
	| 'no-access'
	| 'forbidden'
	| 'missing'
	| 'other';

export interface TraceProblemState {
	kind: TraceProblemKind;
	/** A short heading. */
	title: string;
	/** What it means and what can be done, in a sentence or two. */
	detail: string;
	/** Whether trying again may help. */
	retry: boolean;
}

/** A problem of a read of a trace or a state, as the state it shows. */
export function traceProblemOf(problem: Problem, what: 'execution' | 'message' = 'execution'): TraceProblemState {
	switch (problem.code) {
		case 'expired':
			return {
				kind: 'expired',
				title: 'Expired',
				detail:
					what === 'execution'
						? "The instance's history no longer holds this execution: it was dropped to stay within its size or age."
						: "The instance's history no longer holds this state, or the snapshot it is built from.",
				retry: false
			};
		case 'instance-gone':
			return {
				kind: 'instance-gone',
				title: 'Instance gone',
				detail: 'The instance that held it is gone, and its history with it. Nothing else holds it.',
				retry: false
			};
		case 'trace-timeout':
			return {
				kind: 'searching',
				title: 'Still searching',
				detail: 'The instance did not finish the search in time: a large history is slow to read. Try again, or narrow the filter.',
				retry: true
			};
		case 'instance-unavailable':
			return {
				kind: 'instance-unavailable',
				title: 'Instance unavailable',
				// The Factory's detail says why, such as a Factory that reaches its runtimes through a proxy.
				detail: `The instance that holds it could not be asked now.${problem.detail ? ` ${problem.detail}` : ' It may answer again in a moment.'}`,
				retry: true
			};
		default:
			break;
	}
	if (problem.status === 403) {
		const payloads = /payload/i.test(problem.detail ?? '');
		return {
			kind: payloads ? 'no-access' : 'forbidden',
			title: payloads ? 'No access to payloads' : 'Not allowed',
			detail: problem.detail ?? 'The Factory refused it.',
			retry: false
		};
	}
	if (problem.status === 404) {
		return { kind: 'missing', title: 'Not found', detail: problem.detail ?? `The Factory has no such ${what}.`, retry: false };
	}
	return {
		kind: 'other',
		title: problem.title,
		detail: problem.detail ?? 'The Factory did not answer as expected.',
		retry: true
	};
}

/** How long something took, short: `4 ms`, `1.2 s`, `3 min 4 s`. */
export function formatDuration(milliseconds: number | undefined): string {
	if (milliseconds === undefined || !Number.isFinite(milliseconds)) return '–';
	if (milliseconds < 1) return '<1 ms';
	if (milliseconds < 1000) return `${Math.round(milliseconds)} ms`;
	if (milliseconds < 60_000) return `${(milliseconds / 1000).toFixed(milliseconds < 10_000 ? 1 : 0)} s`;
	const minutes = Math.floor(milliseconds / 60_000);
	const seconds = Math.round((milliseconds % 60_000) / 1000);
	return seconds > 0 ? `${minutes} min ${seconds} s` : `${minutes} min`;
}

/** A size in bytes, short: `512 B`, `12.5 KiB`, `512 MiB`. */
export function formatBytes(bytes: number): string {
	if (!Number.isFinite(bytes) || bytes < 0) return '–';
	if (bytes < 1024) return `${bytes} B`;
	const units = ['KiB', 'MiB', 'GiB', 'TiB'];
	let value = bytes / 1024;
	let unit = 0;
	while (value >= 1024 && unit < units.length - 1) {
		value /= 1024;
		unit += 1;
	}
	return `${value < 10 ? value.toFixed(1).replace(/\.0$/, '') : Math.round(value)} ${units[unit]}`;
}
