// Server-sent events read from a `fetch` body: the turn of the assistant is
// answered to a POST, which `EventSource` cannot send.
//
// `parseSse` is the whole format as a pure function over text: it takes what
// was left over and the next piece, and answers the events that piece
// completed and what is left over now. A piece may end anywhere, inside a
// line or between the two characters of a CRLF. `SseDecoder` puts a UTF-8
// decoder in front of it, so that bytes may end inside a character too.
//
// The format (WHATWG HTML, "server-sent events"): lines end in CRLF, LF or
// CR; a blank line ends an event; `event:` names it (`message` by default);
// each `data:` adds a line to its data; a line that starts with `:` is a
// comment; one space after the colon is dropped; an event without data is
// not dispatched. One leniency: at the end of the stream an event that has
// data but no blank line after it is dispatched, so that a last event without
// its final newline is not lost.

export interface SseEvent {
	/** The event's name; `message` when it has none. */
	event: string;
	/** Its data lines, joined by "\n". */
	data: string;
	/** Its `id:`, when it has one. */
	id?: string;
}

export interface SseParse {
	events: SseEvent[];
	/** The text not consumed yet: give it back with the next piece. */
	rest: string;
}

/** The next line break in `text` from `from`: its index and length, or undefined. */
function lineBreak(text: string, from: number): { at: number; length: number } | undefined {
	for (let index = from; index < text.length; index++) {
		const char = text.charCodeAt(index);
		if (char === 10) return { at: index, length: 1 };
		if (char === 13) {
			// A CR at the end of the text may be the first half of a CRLF: wait for more.
			if (index + 1 === text.length) return undefined;
			return { at: index, length: text.charCodeAt(index + 1) === 10 ? 2 : 1 };
		}
	}
	return undefined;
}

/**
 * Parses `rest + piece`. With `final`, the stream has ended: the last line
 * needs no line break, and an event left without its blank line is
 * dispatched when it has data.
 */
export function parseSse(rest: string, piece: string, final = false): SseParse {
	// At the end, a line break ends the last line and a blank line its event;
	// blank lines beyond those dispatch nothing.
	if (final) return { events: parseSse(rest, piece + '\n\n').events, rest: '' };

	const text = rest + piece;
	const events: SseEvent[] = [];

	let event = '';
	let data: string[] = [];
	let id: string | undefined;
	let blockStart = 0;
	let position = 0;

	const dispatch = () => {
		if (data.length > 0) {
			const out: SseEvent = { event: event || 'message', data: data.join('\n') };
			if (id !== undefined) out.id = id;
			events.push(out);
		}
		event = '';
		data = [];
		id = undefined;
	};

	for (;;) {
		const end = lineBreak(text, position);
		if (!end) break;
		const line = text.slice(position, end.at);
		position = end.at + end.length;
		if (line === '') {
			dispatch();
			blockStart = position;
			continue;
		}
		if (line.startsWith(':')) continue;
		const colon = line.indexOf(':');
		const field = colon < 0 ? line : line.slice(0, colon);
		let value = colon < 0 ? '' : line.slice(colon + 1);
		if (value.startsWith(' ')) value = value.slice(1);
		if (field === 'event') event = value;
		else if (field === 'data') data.push(value);
		else if (field === 'id' && !value.includes('\0')) id = value;
		// `retry` and unknown fields are ignored.
	}

	// The block in progress is parsed again when the rest of it arrives.
	return { events, rest: text.slice(blockStart) };
}

/** Bytes in, events out: a stream's chunks may end anywhere, a UTF-8 character included. */
export class SseDecoder {
	readonly #utf8 = new TextDecoder('utf-8');
	#rest = '';

	/** The events completed by this chunk. */
	push(chunk: Uint8Array): SseEvent[] {
		const parsed = parseSse(this.#rest, this.#utf8.decode(chunk, { stream: true }));
		this.#rest = parsed.rest;
		return parsed.events;
	}

	/** The stream has ended: what is left, if it makes an event. */
	end(): SseEvent[] {
		const parsed = parseSse(this.#rest, this.#utf8.decode(), true);
		this.#rest = '';
		return parsed.events;
	}
}
