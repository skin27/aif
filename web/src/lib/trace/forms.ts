// The two forms of trace mode, as pure functions: the trace profile of an
// integration (with what changing it does), and a run in the workbench's
// sandbox (a flow, a revision, headers and a body, perhaps taken from a
// message that was opened). Tested without a browser.

import type { SandboxRunRequest, SandboxStep, TraceMessage, Tracing, TracingInstance, TracingProfile } from '../api/types.ts';
import { formatBytes } from './list.ts';
import { editableBody, editableHeaders, headerRows } from './message.ts';

// --- the trace profile ---------------------------------------------------------

export const PROFILES = ['all', 'marked', 'off'] as const satisfies readonly TracingProfile[];

export const PROFILE_LABEL: Record<TracingProfile, string> = {
	all: 'All flows',
	marked: 'Marked flows only',
	off: 'Off'
};

export const PROFILE_MEANING: Record<TracingProfile, string> = {
	all: 'Every flow that does not say history: false is recorded.',
	marked: 'Only flows that say history: true are recorded.',
	off: 'Nothing is recorded: Trace mode shows no executions.'
};

/** What setting `picked` would do, in words; `undefined` when it is the profile there is. */
export function profileWarning(current: TracingProfile | undefined, picked: TracingProfile): string | undefined {
	if (current === undefined || current === picked) return undefined;
	const restart = 'Setting it restarts every runtime of the integration, one instance at a time.';
	if (picked === 'off') return `${restart} From then on nothing is recorded, and what the instances recorded is no longer readable.`;
	return `${restart} What an instance recorded before stays readable while it lives.`;
}

/** A length of time in words: `24 hours`, `90 minutes`, `2 days`. */
export function spanText(milliseconds: number): string {
	const minutes = Math.round(milliseconds / 60_000);
	if (minutes < 120) return `${minutes} ${minutes === 1 ? 'minute' : 'minutes'}`;
	const hours = Math.round(minutes / 60);
	if (hours < 72) return `${hours} hours`;
	return `${Math.round(hours / 24)} days`;
}

/** How far back the history of an instance goes, in words. */
export function windowText(instance: TracingInstance, now: Date): string {
	if (!instance.oldest) return 'It does not say how far back its history goes.';
	const oldest = Date.parse(instance.oldest);
	if (Number.isNaN(oldest)) return 'It does not say how far back its history goes.';
	const back = Math.max(0, now.getTime() - oldest);
	return `Its history goes back ${back < 60_000 ? 'less than a minute' : spanText(back)}.`;
}

/** An instance's history in one line: its window, its size against the bound, and whether recording stopped. */
export function instanceHistory(instance: TracingInstance, tracing: Pick<Tracing, 'maxBytes'>, now: Date): string {
	const parts = [windowText(instance, now), `It holds ${formatBytes(instance.bytes)} of at most ${formatBytes(tracing.maxBytes)}.`];
	if (instance.failed) parts.push('Recording stopped: a write failed. It records nothing until the instance restarts.');
	return parts.join(' ');
}

// --- a run in the sandbox ------------------------------------------------------

/** The most headers a run takes, and its largest body in bytes of UTF-8. */
export const SANDBOX_MOST_HEADERS = 50;
export const SANDBOX_MOST_BODY = 1024 * 1024;

export interface ParsedHeaders {
	headers: Record<string, string>;
	/** Per line (from 1): what is wrong with it. */
	errors: { line: number; message: string }[];
}

/** Headers written one per line as `Name: value`. Empty lines are skipped. */
export function parseHeaders(text: string): ParsedHeaders {
	const headers: Record<string, string> = {};
	const errors: ParsedHeaders['errors'] = [];
	text.split(/\r?\n/).forEach((raw, index) => {
		const line = raw.trim();
		if (!line) return;
		const colon = line.indexOf(':');
		if (colon <= 0) {
			errors.push({ line: index + 1, message: `Line ${index + 1} is not "Name: value".` });
			return;
		}
		const name = line.slice(0, colon).trim();
		const value = line.slice(colon + 1).trim();
		if (/\s/.test(name)) {
			errors.push({ line: index + 1, message: `Line ${index + 1}: a header name has no spaces.` });
			return;
		}
		if (name in headers) {
			errors.push({ line: index + 1, message: `Line ${index + 1}: ${name} is given twice.` });
			return;
		}
		headers[name] = value;
	});
	if (Object.keys(headers).length > SANDBOX_MOST_HEADERS) errors.push({ line: 0, message: `At most ${SANDBOX_MOST_HEADERS} headers.` });
	return { headers, errors };
}

/** Headers as the form writes them: one per line, `Name: value`. */
export function headersText(headers: Record<string, string>): string {
	return Object.entries(headers)
		.map(([name, value]) => `${name}: ${value}`)
		.join('\n');
}

export interface SandboxPrefill {
	headers: string;
	body: string;
	/** What was not taken over from the message, and why, in words. */
	left: string[];
}

/**
 * The form taken from a message that was opened: its headers that are text
 * (never a masked one: `***` is not its value) and its body when it is whole
 * text. What was not taken is said.
 */
export function prefillFrom(message: TraceMessage): SandboxPrefill {
	const headers = editableHeaders(message);
	const left: string[] = [];
	const masked = headerRows(message).filter((row) => row.masked).map((row) => row.name);
	if (masked.length > 0) left.push(`${masked.join(', ')}: masked, its value is not known here.`);
	const other = headerRows(message).filter((row) => !row.masked && !(row.name in headers)).map((row) => row.name);
	if (other.length > 0) left.push(`${other.join(', ')}: left out by the history, cut, or not text.`);
	const body = editableBody(message);
	if (body === undefined) left.push('The body: it is not whole text here (cut, left out, or binary).');
	return { headers: headersText(headers), body: body ?? '', left };
}

export interface SandboxForm {
	flow: string;
	/** `draft`, or the number of a version, as text. */
	revision: string;
	headers: string;
	body: string;
}

export interface SandboxCheck {
	request?: SandboxRunRequest;
	errors: { flow?: string; revision?: string; headers?: string; body?: string };
}

/** The request of a form, or what is wrong with it. */
export function checkSandbox(form: SandboxForm): SandboxCheck {
	const errors: SandboxCheck['errors'] = {};
	const flow = form.flow.trim();
	if (!flow) errors.flow = 'Choose a flow.';
	let version: number | undefined;
	if (form.revision !== 'draft') {
		version = Number(form.revision);
		if (!Number.isInteger(version) || version < 1) errors.revision = 'Choose the draft or a version.';
	}
	const parsed = parseHeaders(form.headers);
	if (parsed.errors.length > 0) errors.headers = parsed.errors.map((error) => error.message).join(' ');
	if (new TextEncoder().encode(form.body).length > SANDBOX_MOST_BODY) errors.body = 'A body is at most 1 MiB.';
	if (Object.keys(errors).length > 0) return { errors };
	const request: SandboxRunRequest = { flow };
	if (version !== undefined) request.version = version;
	if (Object.keys(parsed.headers).length > 0) request.headers = parsed.headers;
	if (form.body !== '') request.body = form.body;
	return { request, errors };
}

/** What a step of a sandbox run did, in a line. */
export function sandboxStepSentence(step: SandboxStep): string {
	const parts: string[] = [];
	if (step.error) parts.push(`failed: ${step.error}`);
	const set = Object.keys(step.headersSet ?? {});
	if (set.length > 0) parts.push(`set ${set.join(', ')}`);
	if (step.headersRemoved?.length) parts.push(`removed ${step.headersRemoved.join(', ')}`);
	if (step.bodyBefore !== undefined && step.bodyAfter !== undefined && step.bodyBefore !== step.bodyAfter) parts.push('changed the body');
	if (parts.length === 0) parts.push('changed nothing');
	return parts.join('; ');
}
