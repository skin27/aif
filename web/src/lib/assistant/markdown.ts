// The Markdown of the assistant's messages, as a tree the page renders with
// text nodes and a few elements of its own: no HTML is ever made from the
// text, so markup in it (raw HTML, an injected tag in a quoted error) shows
// as the characters it is.
//
// The subset: paragraphs (a line break inside one is kept), emphasis
// (`*em*`, `_em_`, `**strong**`, `__strong__`, `***both***`), inline code,
// fenced code blocks (``` or ~~~; one left open runs to the end), lists
// (`-`, `*`, `+`, `1.`, `1)`), and links whose target is `http`, `https` or a
// path of this app. A heading line (`# ...`) is shown as a strong paragraph.
// Everything else is text: a link to any other target shows as written.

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
	| { type: 'list'; ordered: boolean; start: number; items: Inline[][] };

/** How deep emphasis may nest before the rest is text. */
const MAX_DEPTH = 6;
/** The longest link text and target that are looked for. */
const MAX_LABEL = 1000;
const MAX_TARGET = 2000;

const FENCE = /^ {0,3}(`{3,}|~{3,})(.*)$/;
const HEADING = /^ {0,3}#{1,6}(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$/;
const ITEM = /^ {0,3}(?:([-*+])|(\d{1,9})[.)])[ \t]+(.*)$/;
const CONTINUATION = /^(?: {2,}|\t)\S/;
const PUNCTUATION = /[!"#$%&'()*+,\-./:;<=>?@[\\\]^_`{|}~]/;
const WORD = /[\p{L}\p{N}]/u;

/**
 * Where a link may go: `http` and `https` URLs, opened apart from the app,
 * and a path of this app. Nothing with white space, a control character or a
 * backslash (a browser reads `/\host` as another host).
 */
export function safeHref(target: string): { href: string; external: boolean } | undefined {
	if (target === '' || /[\s\u0000-\u001f\u007f\\]/.test(target)) return undefined;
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

export function parseMarkdown(source: string): Block[] {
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

		const heading = HEADING.exec(line);
		if (heading) {
			blocks.push({ type: 'heading', children: parseInline(heading[1] ?? '') });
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

/** The length of the run of `char` at `at`. */
function runAt(text: string, at: number, char: string): number {
	let end = at;
	while (text[end] === char) end++;
	return end - at;
}

/** Where the code span opened by `size` backticks at `from` closes, or -1. */
function codeClose(text: string, from: number, size: number): number {
	let at = from;
	while (at < text.length) {
		const next = text.indexOf('`', at);
		if (next < 0) return -1;
		const run = runAt(text, next, '`');
		if (run === size) return next;
		at = next + run;
	}
	return -1;
}

const isSpace = (char: string | undefined) => char === undefined || /\s/.test(char);
const isWord = (char: string | undefined) => char !== undefined && WORD.test(char);

/**
 * Where the emphasis of `size` delimiters `char` that opens at `from` closes:
 * the index of its closing delimiters, or -1. Code spans and escapes are
 * skipped; a run of the other size is nested emphasis and is skipped too.
 */
function emphasisClose(text: string, from: number, char: string, size: number): number {
	let at = from;
	while (at < text.length) {
		const current = text[at];
		if (current === '\\') {
			at += 2;
			continue;
		}
		if (current === '`') {
			const run = runAt(text, at, '`');
			const close = codeClose(text, at + run, run);
			at = close < 0 ? at + run : close + run;
			continue;
		}
		if (current === char) {
			const run = runAt(text, at, char);
			const closer = at + run - size;
			// `***` closes an inner and an outer emphasis at once: its last delimiters are ours.
			const fits = run === size || (run === 3 && size < 3);
			if (fits && !isSpace(text[closer - 1]) && closer > from && (char !== '_' || !isWord(text[at + run]))) {
				return closer;
			}
			at += run;
			continue;
		}
		at++;
	}
	return -1;
}

/** A link at `from` (a `[`): its text, its target and where it ends; undefined when there is none. */
function linkAt(text: string, from: number): { label: string; target: string; end: number } | undefined {
	let depth = 0;
	let close = -1;
	for (let at = from; at < text.length && at - from <= MAX_LABEL; at++) {
		const char = text[at];
		if (char === '\\') {
			at++;
		} else if (char === '[') {
			depth++;
		} else if (char === ']') {
			depth--;
			if (depth === 0) {
				close = at;
				break;
			}
		}
	}
	if (close < 0 || text[close + 1] !== '(') return undefined;

	let parens = 0;
	for (let at = close + 2; at < text.length && at - close <= MAX_TARGET; at++) {
		const char = text[at]!;
		if (char === '(') parens++;
		else if (char === ')') {
			if (parens === 0) return { label: text.slice(from + 1, close), target: text.slice(close + 2, at).trim(), end: at + 1 };
			parens--;
		} else if (char === '\n') return undefined;
	}
	return undefined;
}

export function parseInline(text: string, depth = 0, links = true): Inline[] {
	const out: Inline[] = [];
	let buffer = '';
	const flush = () => {
		if (buffer) out.push({ type: 'text', text: buffer });
		buffer = '';
	};

	let at = 0;
	while (at < text.length) {
		const char = text[at]!;

		if (char === '\\' && at + 1 < text.length && PUNCTUATION.test(text[at + 1]!)) {
			buffer += text[at + 1];
			at += 2;
			continue;
		}

		if (char === '`') {
			const run = runAt(text, at, '`');
			const close = codeClose(text, at + run, run);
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
			const run = runAt(text, at, char);
			const opens =
				run <= 3 && depth < MAX_DEPTH && !isSpace(text[at + run]) && (char !== '_' || !isWord(text[at - 1]));
			if (opens) {
				const close = emphasisClose(text, at + run, char, run);
				if (close > at + run) {
					const inner = parseInline(text.slice(at + run, close), depth + 1, links);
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
			const link = linkAt(text, at);
			if (link) {
				const safe = safeHref(link.target);
				if (safe) {
					flush();
					out.push({ type: 'link', ...safe, children: parseInline(link.label, depth + 1, false) });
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

// --- plain text -----------------------------------------------------------------

function plainInline(nodes: Inline[]): string {
	return nodes.map((node) => (node.type === 'text' || node.type === 'code' ? node.text : plainInline(node.children))).join('');
}

/** The text of a message without its marks: for a screen reader's announcement. */
export function plainText(source: string): string {
	return parseMarkdown(source)
		.map((block) =>
			block.type === 'code'
				? block.text
				: block.type === 'list'
					? block.items.map(plainInline).join('\n')
					: plainInline(block.children)
		)
		.join('\n')
		.trim();
}
