// The Markdown of the assistant's messages, as a tree the page renders with
// text nodes and a few elements of its own: no HTML is ever made from the
// text, so markup in it (raw HTML, an injected tag in a quoted error) shows
// as the characters it is.
//
// The subset: paragraphs (a line break inside one is kept), emphasis
// (`*em*`, `_em_`, `**strong**`, `__strong__`, `***both***`), inline code,
// fenced code blocks (``` or ~~~; one left open runs to the end), lists
// (`-`, `*`, `+`, `1.`, `1)`), and links whose target is `http`, `https` or a
// path of this app (a link text has no brackets in it). A heading line
// (`# ...`) is shown as a strong paragraph. Everything else is text: a link
// to any other target shows as written.
//
// The text is untrusted and can be long (an error text full of `*` and `_`),
// so the parse is linear in its length: every search for a closing
// delimiter remembers where it failed, and a later search from there on
// fails at once. Beyond MARKDOWN_LIMIT characters a message is plain text.

export type Inline =
	| { type: 'text'; text: string }
	| { type: 'code'; text: string }
	| { type: 'em'; children: Inline[] }
	| { type: 'strong'; children: Inline[] }
	| { type: 'link'; href: string; external: boolean; children: Inline[] };

export type Block =
	| { type: 'paragraph'; children: Inline[] }
	| { type: 'heading'; children: Inline[] }
	| { type: 'code'; info: string; text: string }
	| { type: 'list'; ordered: boolean; start: number; items: Inline[][] }
	/** The rest of a message beyond MARKDOWN_LIMIT: as it is, without marks. */
	| { type: 'plain'; text: string };

/** How much of a message gets Markdown treatment; the rest is plain text. */
export const MARKDOWN_LIMIT = 20_000;
/** How deep emphasis may nest before the rest is text. */
const MAX_DEPTH = 6;
/** The longest link text and target that are looked for. */
const MAX_LABEL = 1000;
const MAX_TARGET = 2000;

const FENCE = /^ {0,3}(`{3,}|~{3,})(.*)$/;
const HEADING = /^ {0,3}#{1,6}(?=[ \t]|$)/;
const ITEM = /^ {0,3}(?:([-*+])|(\d{1,9})[.)])[ \t]+(.*)$/;
const CONTINUATION = /^(?: {2,}|\t)\S/;
const PUNCTUATION = /[!"#$%&'()*+,\-./:;<=>?@[\\\]^_`{|}~]/;
const WORD = /[\p{L}\p{N}]/u;
/** White space, control and format characters (zero width, direction marks): never in a link target. */
const UNSAFE_IN_TARGET = /[\s\u0000-\u001f\u007f-\u009f\\​-‏‪-‮⁠-⁤﻿]/;

/**
 * Where a link may go: `http` and `https` URLs, opened apart from the app,
 * and a path of this app. Nothing with white space, a control or format
 * character, or a backslash (a browser reads `/\host` as another host).
 */
export function safeHref(target: string): { href: string; external: boolean } | undefined {
	if (target === '' || UNSAFE_IN_TARGET.test(target)) return undefined;
	if (/^https?:\/\/[^/?#]/i.test(target)) return { href: target, external: true };
	if (target.startsWith('/') && !target.startsWith('//')) return { href: target, external: false };
	return undefined;
}

// --- blocks -------------------------------------------------------------------

function itemOf(line: string): { ordered: boolean; start: number; text: string } | undefined {
	const match = ITEM.exec(line);
	if (!match) return undefined;
	return { ordered: match[2] !== undefined, start: match[2] ? Number(match[2]) : 1, text: match[3] ?? '' };
}

function closesFence(line: string, fence: string): boolean {
	const match = /^ {0,3}(`{3,}|~{3,})[ \t]*$/.exec(line);
	return match !== null && match[1]![0] === fence[0] && match[1]!.length >= fence.length;
}

/** The text of a heading line, without its marks; undefined when the line is none. */
function headingOf(line: string): string | undefined {
	const match = HEADING.exec(line);
	if (!match) return undefined;
	let text = line.slice(match[0].length).trim();
	// A closing run of `#` goes, when white space is before it (or it is all there is).
	let end = text.length;
	while (end > 0 && text[end - 1] === '#') end--;
	if (end < text.length && (end === 0 || text[end - 1] === ' ' || text[end - 1] === '\t')) text = text.slice(0, end).trimEnd();
	return text;
}

/** Where a long message is cut: at a line break near the limit, or at the limit. */
function cutOf(source: string): number {
	const lineBreak = source.lastIndexOf('\n', MARKDOWN_LIMIT);
	return lineBreak > MARKDOWN_LIMIT * 0.75 ? lineBreak : MARKDOWN_LIMIT;
}

export function parseMarkdown(source: string): Block[] {
	if (source.length > MARKDOWN_LIMIT) {
		const cut = cutOf(source);
		return [...parseMarkdown(source.slice(0, cut)), { type: 'plain', text: source.slice(cut).replace(/^\n/, '') }];
	}

	const lines = source.replace(/\r\n?/g, '\n').split('\n');
	const blocks: Block[] = [];
	let index = 0;

	const blank = (line: string | undefined) => line === undefined || line.trim() === '';
	const starts = (line: string) => FENCE.test(line) || HEADING.test(line) || itemOf(line) !== undefined;

	while (index < lines.length) {
		const line = lines[index]!;
		if (blank(line)) {
			index++;
			continue;
		}

		const fence = FENCE.exec(line);
		// A backtick fence's info string has no backtick: "```a``` b" is inline code.
		if (fence && !(fence[1]![0] === '`' && fence[2]!.includes('`'))) {
			const body: string[] = [];
			index++;
			while (index < lines.length && !closesFence(lines[index]!, fence[1]!)) body.push(lines[index++]!);
			index++; // the closing fence, or past the end
			blocks.push({ type: 'code', info: fence[2]!.trim().split(/\s+/)[0] ?? '', text: body.join('\n') });
			continue;
		}

		const heading = headingOf(line);
		if (heading !== undefined) {
			blocks.push({ type: 'heading', children: parseInline(heading) });
			index++;
			continue;
		}

		const first = itemOf(line);
		if (first) {
			const items: string[][] = [];
			while (index < lines.length) {
				const current = lines[index]!;
				const item = itemOf(current);
				if (item && item.ordered === first.ordered) {
					items.push([item.text]);
					index++;
				} else if (!item && items.length > 0 && CONTINUATION.test(current) && !blank(lines[index - 1])) {
					items[items.length - 1]!.push(current.trim());
					index++;
				} else if (blank(current) && itemOf(lines[index + 1] ?? '')?.ordered === first.ordered) {
					index++;
				} else {
					break;
				}
			}
			blocks.push({
				type: 'list',
				ordered: first.ordered,
				start: first.start,
				items: items.map((item) => parseInline(item.join('\n')))
			});
			continue;
		}

		const paragraph: string[] = [line.trim()];
		index++;
		while (index < lines.length && !blank(lines[index]) && !starts(lines[index]!)) {
			paragraph.push(lines[index++]!.trim());
		}
		blocks.push({ type: 'paragraph', children: parseInline(paragraph.join('\n')) });
	}
	return blocks;
}

// --- inlines ------------------------------------------------------------------
//
// One text, parsed in ranges of it: the content of an emphasis or of a link
// text is a range of the same text, so what a search learned holds for it.
// The scan of a range and the search for a closer step alike (an escape, a
// code span, a run of delimiters, a link, or one character), so that a
// search from a later position visits a subset of what an earlier one did:
// when the search for a closer of one kind found none from position p up to
// the range's end, none is found from any later position either.

interface Link {
	label: { from: number; to: number };
	target: string;
	end: number;
}

class Scan {
	readonly text: string;
	/** Per run length, the start of every run of backticks, in order. */
	#ticks?: Map<number, number[]>;
	/** Per kind of closer and range end, the earliest position a search found none from. */
	readonly #failed = new Map<string, number>();

	constructor(text: string) {
		this.text = text;
	}

	/** The length of the run of `char` at `at`, up to `hi`. */
	run(at: number, char: string, hi: number): number {
		let end = at;
		while (end < hi && this.text[end] === char) end++;
		return end - at;
	}

	/** Where the code span opened by `size` backticks closes before `hi` (at or after `from`), or -1. */
	codeClose(from: number, size: number, hi: number): number {
		if (!this.#ticks) {
			this.#ticks = new Map();
			const text = this.text;
			for (let at = text.indexOf('`'); at >= 0; ) {
				let end = at;
				while (text[end] === '`') end++;
				const list = this.#ticks.get(end - at) ?? [];
				list.push(at);
				this.#ticks.set(end - at, list);
				at = text.indexOf('`', end);
			}
		}
		const starts = this.#ticks.get(size);
		if (!starts) return -1;
		// The first run of this length at or after `from`.
		let low = 0;
		let high = starts.length;
		while (low < high) {
			const middle = (low + high) >> 1;
			if (starts[middle]! < from) low = middle + 1;
			else high = middle;
		}
		const close = starts[low];
		return close !== undefined && close + size <= hi ? close : -1;
	}

	/** A link at `from` (a `[`) that ends before `hi`, or undefined. */
	link(from: number, hi: number): Link | undefined {
		const text = this.text;
		let close = -1;
		for (let at = from + 1; at < hi && at - from <= MAX_LABEL; at++) {
			const char = text[at];
			if (char === '\\') at++;
			else if (char === '[') return undefined;
			else if (char === ']') {
				close = at;
				break;
			}
		}
		if (close < 0 || text[close + 1] !== '(') return undefined;
		let parens = 0;
		for (let at = close + 2; at < hi && at - close <= MAX_TARGET; at++) {
			const char = text[at]!;
			if (char === '(') parens++;
			else if (char === ')') {
				if (parens === 0) return { label: { from: from + 1, to: close }, target: text.slice(close + 2, at), end: at + 1 };
				parens--;
			} else if (/\s/.test(char)) return undefined;
		}
		return undefined;
	}

	/**
	 * Where the emphasis of `size` delimiters `char` that opens before `from`
	 * closes, before `hi`: the index of its closing delimiters, or -1.
	 */
	emphasisClose(from: number, hi: number, char: string, size: number, links: boolean): number {
		const key = `${char}${size}${links ? 'l' : ''}:${hi}`;
		const failed = this.#failed.get(key);
		if (failed !== undefined && from >= failed) return -1;
		const text = this.text;
		let at = from;
		while (at < hi) {
			const current = text[at]!;
			if (current === '\\' && at + 1 < hi && PUNCTUATION.test(text[at + 1]!)) {
				at += 2;
			} else if (current === '`') {
				const run = this.run(at, '`', hi);
				const close = this.codeClose(at + run, run, hi);
				at = close < 0 ? at + run : close + run;
			} else if (current === '[' && links) {
				at = this.link(at, hi)?.end ?? at + 1;
			} else if (current === '*' || current === '_') {
				const run = this.run(at, current, hi);
				if (current === char) {
					// `***` closes an inner and an outer emphasis at once: its last delimiters are ours.
					const fits = run === size || (run === 3 && size < 3);
					const closer = at + run - size;
					if (fits && closer > from && !isSpace(text[closer - 1]) && (char !== '_' || !isWord(at + run < hi ? text[at + run] : undefined))) {
						return closer;
					}
				}
				at += run;
			} else {
				at++;
			}
		}
		this.#failed.set(key, Math.min(failed ?? Infinity, from));
		return -1;
	}

	inline(lo: number, hi: number, depth: number, links: boolean): Inline[] {
		const text = this.text;
		const out: Inline[] = [];
		let buffer = '';
		const flush = () => {
			if (buffer) out.push({ type: 'text', text: buffer });
			buffer = '';
		};

		let at = lo;
		while (at < hi) {
			const char = text[at]!;

			if (char === '\\' && at + 1 < hi && PUNCTUATION.test(text[at + 1]!)) {
				buffer += text[at + 1];
				at += 2;
				continue;
			}

			if (char === '`') {
				const run = this.run(at, '`', hi);
				const close = this.codeClose(at + run, run, hi);
				if (close < 0) {
					buffer += '`'.repeat(run);
					at += run;
					continue;
				}
				let code = text.slice(at + run, close).replace(/\n/g, ' ');
				if (code.length > 2 && code.startsWith(' ') && code.endsWith(' ') && code.trim() !== '') code = code.slice(1, -1);
				flush();
				out.push({ type: 'code', text: code });
				at = close + run;
				continue;
			}

			if (char === '*' || char === '_') {
				const run = this.run(at, char, hi);
				const before = at > lo ? text[at - 1] : undefined;
				const opens =
					run <= 3 && depth < MAX_DEPTH && !isSpace(at + run < hi ? text[at + run] : undefined) && (char !== '_' || !isWord(before));
				if (opens) {
					const close = this.emphasisClose(at + run, hi, char, run, links);
					if (close > at + run) {
						const inner = this.inline(at + run, close, depth + 1, links);
						flush();
						if (run === 1) out.push({ type: 'em', children: inner });
						else if (run === 2) out.push({ type: 'strong', children: inner });
						else out.push({ type: 'strong', children: [{ type: 'em', children: inner }] });
						at = close + run;
						continue;
					}
				}
				buffer += char.repeat(run);
				at += run;
				continue;
			}

			if (char === '[' && links) {
				const link = this.link(at, hi);
				if (link) {
					const safe = safeHref(link.target);
					if (safe) {
						flush();
						out.push({ type: 'link', ...safe, children: this.inline(link.label.from, link.label.to, depth + 1, false) });
					} else {
						// Shown as written: nothing of it is hidden, nothing of it is followed.
						buffer += text.slice(at, link.end);
					}
					at = link.end;
					continue;
				}
			}

			buffer += char;
			at++;
		}
		flush();
		return out;
	}
}

const isSpace = (char: string | undefined) => char === undefined || /\s/.test(char);
const isWord = (char: string | undefined) => char !== undefined && WORD.test(char);

export function parseInline(text: string): Inline[] {
	return new Scan(text).inline(0, text.length, 0, true);
}

// --- plain text -----------------------------------------------------------------

function plainInline(nodes: Inline[]): string {
	return nodes.map((node) => (node.type === 'text' || node.type === 'code' ? node.text : plainInline(node.children))).join('');
}

/** The text of a message without its marks: for a screen reader's announcement. */
export function plainText(source: string): string {
	return parseMarkdown(source)
		.map((block) =>
			block.type === 'code' || block.type === 'plain'
				? block.text
				: block.type === 'list'
					? block.items.map(plainInline).join('\n')
					: plainInline(block.children)
		)
		.join('\n')
		.trim();
}
