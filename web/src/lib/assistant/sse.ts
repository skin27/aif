// Server-sent events read from a `fetch` body: the turn of the assistant is
// answered to a POST, which `EventSource` cannot send.
//
// `feedSse` is the whole format as a function of a state and the next piece
// of text: it answers the events that piece completed, and leaves in the
// state what it needs for the next piece (the line in progress, the fields of
// the event in progress, whether the piece ended in a CR). It looks at every
// character once, so an event of megabytes cut in many pieces costs no more
// than one in a single piece. A piece may end anywhere, inside a line or
// between the two characters of a CRLF. `SseDecoder` puts a UTF-8 decoder in
// front of it, so that bytes may end inside a character too.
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

/** What the parse of a stream carries from one piece to the next. Made by `sseState`, owned by one stream. */
export interface SseState {
	/** The pieces of the line in progress. */
	line: string[];
	/** The last piece ended in a CR: an LF that starts the next one belongs to it. */
	cr: boolean;
	event: string;
	data: string[];
	id: string | undefined;
}

export function sseState(): SseState {
	return { line: [], cr: false, event: '', data: [], id: undefined };
}

function takeLine(state: SseState, line: string, events: SseEvent[]): void {
	if (line === '') {
		if (state.data.length > 0) {
			const out: SseEvent = { event: state.event || 'message', data: state.data.join('\n') };
			if (state.id !== undefined) out.id = state.id;
			events.push(out);
		}
		state.event = '';
		state.data = [];
		state.id = undefined;
		return;
	}
	if (line.charCodeAt(0) === 58) return; // ':' a comment
	const colon = line.indexOf(':');
	const field = colon < 0 ? line : line.slice(0, colon);
	let value = colon < 0 ? '' : line.slice(colon + 1);
	if (value.charCodeAt(0) === 32) value = value.slice(1);
	if (field === 'event') state.event = value;
	else if (field === 'data') state.data.push(value);
	else if (field === 'id' && !value.includes('\0')) state.id = value;
	// `retry` and unknown fields are ignored.
}

/**
 * Parses the next piece of a stream into `state`, and answers the events it
 * completed. With `final`, the stream has ended: the last line needs no line
 * break, and an event left without its blank line is dispatched when it has
 * data.
 */
export function feedSse(state: SseState, piece: string, final = false): SseEvent[] {
	const events: SseEvent[] = [];
	let start = 0;
	if (state.cr && piece.charCodeAt(0) === 10) start = 1;
	if (piece.length > 0) state.cr = false;

	for (let index = start; index < piece.length; index++) {
		const char = piece.charCodeAt(index);
		if (char !== 10 && char !== 13) continue;
		const tail = piece.slice(start, index);
		const line = state.line.length > 0 ? state.line.join('') + tail : tail;
		state.line = [];
		takeLine(state, line, events);
		if (char === 13) {
			if (index + 1 < piece.length) {
				if (piece.charCodeAt(index + 1) === 10) index++;
			} else {
				state.cr = true;
			}
		}
		start = index + 1;
	}
	if (start < piece.length) state.line.push(piece.slice(start));

	if (final) {
		if (state.line.length > 0) {
			takeLine(state, state.line.join(''), events);
			state.line = [];
		}
		takeLine(state, '', events);
		state.cr = false;
	}
	return events;
}

/** The events of a whole text, as a stream that ends after it. */
export function parseSse(text: string): SseEvent[] {
	return feedSse(sseState(), text, true);
}

/** Bytes in, events out: a stream's chunks may end anywhere, a UTF-8 character included. */
export class SseDecoder {
	readonly #utf8 = new TextDecoder('utf-8');
	readonly #state = sseState();

	/** The events completed by this chunk. */
	push(chunk: Uint8Array): SseEvent[] {
		return feedSse(this.#state, this.#utf8.decode(chunk, { stream: true }));
	}

	/** The stream has ended: what is left, if it makes an event. */
	end(): SseEvent[] {
		return feedSse(this.#state, this.#utf8.decode(), true);
	}
}
