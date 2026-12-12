// How the inspector shows a message as it was at a state: its headers (with
// the types they have) and its body, as text and never as HTML. A credential
// header the runtime masked reads `***` and is said to be masked; a value the
// history did not store is said to be left out; a value cut in the answer
// says how much of it is shown. JSON is pretty-printed; base64 is labelled.
// And the diff of two messages, the step's input and output. Pure, tested
// without a browser.

import type { DiffLine, TraceMessage, TraceValueCut } from '../api/types.ts';
import { formatBytes } from './list.ts';

/** What a masked value reads as. Never offered as a value to edit or send back. */
export const MASKED = '***';

export type HeaderType = 'text' | 'number' | 'boolean' | 'map' | 'list' | 'null';

export interface HeaderRow {
	name: string;
	/** The value as text; absent when the history did not store it. */
	value?: string;
	type: HeaderType;
	masked: boolean;
	/** The history did not store it: too large, or of a type it cannot keep. */
	incomplete: boolean;
	/** It was cut in the answer: this much of it is shown. */
	cut?: TraceValueCut;
}

function typeOf(value: unknown): HeaderType {
	if (value === null) return 'null';
	if (Array.isArray(value)) return 'list';
	switch (typeof value) {
		case 'number':
			return 'number';
		case 'boolean':
			return 'boolean';
		case 'object':
			return 'map';
		default:
			return 'text';
	}
}

/** A value of a header as text: a string as it is, anything else as JSON. */
export function valueText(value: unknown): string {
	if (typeof value === 'string') return value;
	try {
		return JSON.stringify(value) ?? String(value);
	} catch {
		return String(value);
	}
}

/** The headers of a message, sorted by name, with those the history left out listed too. */
export function headerRows(message: TraceMessage): HeaderRow[] {
	const masked = new Set(message.masked.map((name) => name.toLowerCase()));
	const incomplete = new Set(message.incomplete);
	const cuts = new Map(message.truncated.map((cut) => [cut.key, cut]));
	const rows: HeaderRow[] = Object.entries(message.headers ?? {}).map(([name, value]) => {
		const row: HeaderRow = {
			name,
			value: valueText(value),
			type: typeOf(value),
			masked: masked.has(name.toLowerCase()) || value === MASKED,
			incomplete: incomplete.has(name)
		};
		const cut = cuts.get(name);
		if (cut) row.cut = cut;
		return row;
	});
	for (const name of incomplete) {
		if (name === 'body' || name in (message.headers ?? {})) continue;
		rows.push({ name, type: 'text', masked: false, incomplete: true });
	}
	return rows.sort((a, b) => a.name.localeCompare(b.name, 'en', { sensitivity: 'base' }) || (a.name < b.name ? -1 : 1));
}

export type BodyKind = 'none' | 'text' | 'json' | 'base64' | 'bytes' | 'incomplete';

export interface BodyView {
	kind: BodyKind;
	/** What it is, in a few words: "JSON", "Text", "Base64 (binary)", ... */
	label: string;
	/** The body as text to show; empty for none and for a body left out. */
	text: string;
	/** Whether `text` was pretty-printed from JSON. */
	pretty: boolean;
	cut?: TraceValueCut;
}

function pretty(value: unknown): string {
	try {
		return JSON.stringify(value, null, 2) ?? String(value);
	} catch {
		return String(value);
	}
}

/** Text that is a JSON object or list, parsed; `undefined` otherwise. */
function jsonOf(text: string): unknown {
	const trimmed = text.trim();
	if (!(trimmed.startsWith('{') && trimmed.endsWith('}')) && !(trimmed.startsWith('[') && trimmed.endsWith(']'))) return undefined;
	try {
		return JSON.parse(trimmed);
	} catch {
		return undefined;
	}
}

/** The body of a message, as the inspector shows it. */
export function bodyView(message: TraceMessage): BodyView {
	const cut = message.truncated.find((entry) => entry.key === 'body');
	const withCut = (view: BodyView): BodyView => (cut ? { ...view, cut } : view);
	if (message.incomplete.includes('body')) {
		return { kind: 'incomplete', label: 'Left out', text: '', pretty: false };
	}
	switch (message.bodyType) {
		case 'none':
			return { kind: 'none', label: 'No body', text: '', pretty: false };
		case 'json':
			return withCut({ kind: 'json', label: 'JSON', text: pretty(message.body), pretty: true });
		case 'base64':
			return withCut({ kind: 'base64', label: 'Base64 (binary, shown encoded)', text: valueText(message.body ?? ''), pretty: false });
		case 'bytes': {
			const text = valueText(message.body ?? '');
			return withCut({ kind: 'bytes', label: 'Bytes, shown as text', text, pretty: false });
		}
		default: {
			const text = valueText(message.body ?? '');
			// A cut text is not parsed: half a JSON document is not JSON.
			const parsed = cut ? undefined : jsonOf(text);
			return parsed !== undefined
				? withCut({ kind: 'json', label: 'Text, shown as JSON', text: pretty(parsed), pretty: true })
				: withCut({ kind: 'text', label: 'Text', text, pretty: false });
		}
	}
}

/** What was cut of a value, in words. */
export function cutSentence(cut: TraceValueCut): string {
	if (cut.kept === 0) return `Left out of the answer: ${formatBytes(cut.size)}, too large to show.`;
	return `Cut: the first ${formatBytes(cut.kept)} of ${formatBytes(cut.size)} are shown.`;
}

/**
 * What is not whole about a message, in words: masked credentials, values
 * the history did not store, values cut in the answer. Empty when it is all
 * there.
 */
export function messageNotes(message: TraceMessage): string[] {
	const notes: string[] = [];
	if (message.masked.length > 0) {
		const names = message.masked.join(', ');
		notes.push(
			`Masked: ${names} ${message.masked.length === 1 ? 'is a credential and reads' : 'are credentials and read'} ${MASKED}. The real value is never shown or sent back.`
		);
	}
	if (message.incomplete.length > 0) {
		notes.push(
			`Incomplete: the history did not store ${message.incomplete.join(', ')} (too large, or of a type it cannot keep). A message with a value left out cannot be replayed.`
		);
	}
	if (message.truncated.length > 0) {
		notes.push(`Truncated: ${message.truncated.map((cut) => `${cut.key} (${formatBytes(cut.kept)} of ${formatBytes(cut.size)})`).join(', ')} ${message.truncated.length === 1 ? 'is' : 'are'} cut here.`);
	}
	return notes;
}

/** Whether a message can be replayed as the history holds it: no value was left out. */
export function replayable(message: TraceMessage): boolean {
	return message.incomplete.length === 0;
}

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

/**
 * The headers a correction may start from: those that are text or a number,
 * neither masked nor left out nor cut, nor the message's id or metadata (DIF's
 * history lists `Message-Id` among the headers). A masked header is never
 * offered: `***` is not its value.
 */
export function editableHeaders(message: TraceMessage): Record<string, string> {
	const out: Record<string, string> = {};
	for (const row of headerRows(message)) {
		if (isMetadata(row.name)) continue;
		if (row.masked || row.incomplete || row.cut || row.value === undefined) continue;
		if (row.type !== 'text' && row.type !== 'number' && row.type !== 'boolean') continue;
		out[row.name] = row.value;
	}
	return out;
}

/** The headers that cannot be corrected here, and why, for the editor to say. */
export function lockedHeaders(message: TraceMessage): { name: string; why: string }[] {
	const out: { name: string; why: string }[] = [];
	for (const row of headerRows(message)) {
		if (isMetadata(row.name)) out.push({ name: row.name, why: "the message's id or metadata: a replay keeps it" });
		else if (row.masked) out.push({ name: row.name, why: 'masked: its value is not known here; it can be removed or set anew' });
		else if (row.incomplete) out.push({ name: row.name, why: 'left out by the history' });
		else if (row.cut) out.push({ name: row.name, why: 'cut in the answer' });
		else if (row.type === 'map' || row.type === 'list' || row.type === 'null') out.push({ name: row.name, why: `a ${row.type}, which a correction cannot set` });
	}
	return out;
}

/**
 * The text an edited body starts from: the body's raw text (a JSON value as
 * compact JSON, text as it is, never the pretty-printed view); `undefined`
 * when the body shown is not whole or not text.
 */
export function editableBody(message: TraceMessage): string | undefined {
	const view = bodyView(message);
	if (view.cut || view.kind === 'incomplete' || view.kind === 'base64') return undefined;
	if (view.kind === 'none') return '';
	// The raw text, not the pretty-printed view: a JSON value as JSON, text as it is.
	if (message.bodyType === 'json') return JSON.stringify(message.body) ?? '';
	return valueText(message.body ?? '');
}

export interface HeaderChange {
	name: string;
	change: 'added' | 'removed' | 'changed';
	before?: string;
	after?: string;
}

export interface MessageDiff {
	headers: HeaderChange[];
	/** The body's lines, or `undefined` when they cannot be compared (one side is not there or not text). */
	body?: DiffLine[];
	/** Why the bodies are not compared, when they are not. */
	bodyNote?: string;
	/** Whether nothing differs. */
	same: boolean;
}

/** The most lines compared; beyond, a diff says so. */
export const MOST_DIFF_LINES = 4000;

/** A line diff (longest common subsequence), as the Factory's diffs read. */
export function lineDiff(before: string, after: string): DiffLine[] {
	const a = before.split('\n');
	const b = after.split('\n');
	const n = a.length;
	const m = b.length;
	// The common prefix and suffix are equal lines; the table is only for what is between.
	let start = 0;
	while (start < n && start < m && a[start] === b[start]) start++;
	let endA = n;
	let endB = m;
	while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
		endA--;
		endB--;
	}
	const midA = a.slice(start, endA);
	const midB = b.slice(start, endB);
	const rows = midA.length + 1;
	const cols = midB.length + 1;
	const table = new Uint32Array(rows * cols);
	for (let i = midA.length - 1; i >= 0; i--) {
		for (let j = midB.length - 1; j >= 0; j--) {
			table[i * cols + j] = midA[i] === midB[j] ? table[(i + 1) * cols + j + 1]! + 1 : Math.max(table[(i + 1) * cols + j]!, table[i * cols + j + 1]!);
		}
	}
	const out: DiffLine[] = [];
	let oldLine = 1;
	let newLine = 1;
	for (let k = 0; k < start; k++) out.push({ op: 'equal', text: a[k]!, oldLine: oldLine++, newLine: newLine++ });
	let i = 0;
	let j = 0;
	while (i < midA.length || j < midB.length) {
		if (i < midA.length && j < midB.length && midA[i] === midB[j]) {
			out.push({ op: 'equal', text: midA[i]!, oldLine: oldLine++, newLine: newLine++ });
			i++;
			j++;
		} else if (i < midA.length && (j >= midB.length || table[(i + 1) * cols + j]! >= table[i * cols + j + 1]!)) {
			// What goes comes before what comes, as the Factory's diffs read.
			out.push({ op: 'remove', text: midA[i]!, oldLine: oldLine++ });
			i++;
		} else {
			out.push({ op: 'add', text: midB[j]!, newLine: newLine++ });
			j++;
		}
	}
	for (let k = endA; k < n; k++) out.push({ op: 'equal', text: a[k]!, oldLine: oldLine++, newLine: newLine++ });
	return out;
}

/** How the output of a step differs from its input. */
export function messageDiff(before: TraceMessage, after: TraceMessage): MessageDiff {
	const was = new Map(headerRows(before).map((row) => [row.name, row]));
	const now = new Map(headerRows(after).map((row) => [row.name, row]));
	const headers: HeaderChange[] = [];
	const shown = (row: HeaderRow) => (row.incomplete ? '(left out)' : (row.value ?? ''));
	for (const [name, row] of now) {
		const old = was.get(name);
		if (!old) headers.push({ name, change: 'added', after: shown(row) });
		else if (shown(old) !== shown(row)) headers.push({ name, change: 'changed', before: shown(old), after: shown(row) });
	}
	for (const [name, row] of was) if (!now.has(name)) headers.push({ name, change: 'removed', before: shown(row) });
	headers.sort((x, y) => x.name.localeCompare(y.name, 'en', { sensitivity: 'base' }));

	const left = bodyView(before);
	const right = bodyView(after);
	const diff: MessageDiff = { headers, same: false };
	if (left.kind === 'incomplete' || right.kind === 'incomplete') {
		diff.bodyNote = 'The bodies are not compared: the history left one of them out.';
	} else {
		const lines = left.text.split('\n').length + right.text.split('\n').length;
		if (lines > MOST_DIFF_LINES) diff.bodyNote = `The bodies are not compared: together they are more than ${MOST_DIFF_LINES} lines.`;
		else diff.body = lineDiff(left.text, right.text);
		if (diff.body && (left.cut || right.cut)) diff.bodyNote = 'One of the bodies is cut here: the comparison is of what is shown.';
	}
	const bodySame = diff.body ? diff.body.every((line) => line.op === 'equal') && left.kind === right.kind : false;
	diff.same = headers.length === 0 && bodySame;
	return diff;
}
