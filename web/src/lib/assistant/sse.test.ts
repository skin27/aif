import { describe, expect, it } from 'vitest';
import { parseSse, SseDecoder, type SseEvent } from './sse.ts';

const utf8 = new TextEncoder();

/** Feeds `bytes` to a decoder in pieces cut at `cuts`, and ends it. */
function decodeCut(bytes: Uint8Array, cuts: number[]): SseEvent[] {
	const decoder = new SseDecoder();
	const events: SseEvent[] = [];
	let from = 0;
	for (const cut of [...cuts, bytes.length]) {
		events.push(...decoder.push(bytes.slice(from, cut)));
		from = cut;
	}
	events.push(...decoder.end());
	return events;
}

/** Every way of cutting `text` into two pieces, and into single bytes. */
function everyCut(text: string): number[][] {
	const length = utf8.encode(text).length;
	const cuts: number[][] = [];
	for (let at = 0; at <= length; at++) cuts.push([at]);
	cuts.push(Array.from({ length }, (_, index) => index));
	return cuts;
}

const TURN =
	'event: turn.start\ndata: {"at":"2026-12-06T10:00:00Z","messageId":"m1"}\n\n' +
	': a comment\n\n' +
	'event: text.delta\ndata: {"at":"2026-12-06T10:00:01Z","text":"Geht’s → 🚀 ok"}\n\n' +
	'event: ping\ndata: {"at":"2026-12-06T10:00:02Z"}\n\n' +
	'event: turn.end\ndata: {"at":"2026-12-06T10:00:03Z","messageId":"m1","stopReason":"end"}\n\n';

const EXPECTED: SseEvent[] = [
	{ event: 'turn.start', data: '{"at":"2026-12-06T10:00:00Z","messageId":"m1"}' },
	{ event: 'text.delta', data: '{"at":"2026-12-06T10:00:01Z","text":"Geht’s → 🚀 ok"}' },
	{ event: 'ping', data: '{"at":"2026-12-06T10:00:02Z"}' },
	{ event: 'turn.end', data: '{"at":"2026-12-06T10:00:03Z","messageId":"m1","stopReason":"end"}' }
];

describe('parseSse', () => {
	it('answers the events a piece completes and keeps the rest', () => {
		const first = parseSse('', 'event: a\ndata: 1\n\nevent: b\nda');
		expect(first.events).toEqual([{ event: 'a', data: '1' }]);

		const second = parseSse(first.rest, 'ta: 2\n\n');
		expect(second.events).toEqual([{ event: 'b', data: '2' }]);
		expect(second.rest).toBe('');
	});

	it('joins data lines, names an unnamed event message, and keeps an id', () => {
		const { events } = parseSse('', 'data: one\ndata:two\ndata\nid: 7\n\n');
		expect(events).toEqual([{ event: 'message', data: 'one\ntwo\n', id: '7' }]);
	});

	it('drops one space after the colon, not more', () => {
		expect(parseSse('', 'data:  two spaces\n\n').events[0]?.data).toBe(' two spaces');
	});

	it('ignores comments, unknown fields, retry, and an event without data', () => {
		const { events } = parseSse('', ': hello\nretry: 10\nfoo: bar\n\nevent: empty\n\ndata: x\n\n');
		expect(events).toEqual([{ event: 'message', data: 'x' }]);
	});

	it('takes CRLF, CR and LF line endings, also a CRLF cut in half', () => {
		expect(parseSse('', 'event: a\r\ndata: 1\r\n\r\nevent: b\rdata: 2\r\revent: c\ndata: 3\n\n').events).toEqual([
			{ event: 'a', data: '1' },
			{ event: 'b', data: '2' },
			{ event: 'c', data: '3' }
		]);

		const half = parseSse('', 'data: 1\r');
		expect(half.events).toEqual([]);
		const rest = parseSse(half.rest, '\n\r\n');
		expect(rest.events).toEqual([{ event: 'message', data: '1' }]);
	});

	it('dispatches a last event without its final newline when the stream ends', () => {
		expect(parseSse('', 'event: turn.end\ndata: {"x":1}', true).events).toEqual([{ event: 'turn.end', data: '{"x":1}' }]);
		expect(parseSse('', 'event: turn.end\ndata: {"x":1}\n', true).events).toEqual([{ event: 'turn.end', data: '{"x":1}' }]);
		expect(parseSse('', 'data: 1\r', true).events).toEqual([{ event: 'message', data: '1' }]);
		// Nothing twice, and nothing from a stream that ended cleanly.
		expect(parseSse('', 'data: 1\n\n', true).events).toEqual([{ event: 'message', data: '1' }]);
		expect(parseSse('', '', true).events).toEqual([]);
	});

	it('gives the same events however the text is cut', () => {
		for (let at = 0; at <= TURN.length; at++) {
			const first = parseSse('', TURN.slice(0, at));
			const second = parseSse(first.rest, TURN.slice(at));
			const last = parseSse(second.rest, '', true);
			expect([...first.events, ...second.events, ...last.events], `cut at ${at}`).toEqual(EXPECTED);
		}
	});
});

describe('SseDecoder', () => {
	it('gives the same events however the bytes are cut, inside a line or inside a character', () => {
		const bytes = utf8.encode(TURN);
		for (const cuts of everyCut(TURN)) {
			expect(decodeCut(bytes, cuts), `cuts at ${cuts.join(',')}`).toEqual(EXPECTED);
		}
	});

	it('cuts inside a four-byte character are put back together', () => {
		const bytes = utf8.encode('data: 🚀\n\n');
		const rocket = bytes.indexOf(0xf0);
		expect(decodeCut(bytes, [rocket + 1, rocket + 2, rocket + 3])).toEqual([{ event: 'message', data: '🚀' }]);
	});

	it('a stream without a final newline still gives its last event', () => {
		const text = 'event: text.delta\ndata: {"text":"é"}\n\nevent: turn.end\ndata: {"stopReason":"end"}';
		const bytes = utf8.encode(text);
		for (const cuts of everyCut(text)) {
			expect(decodeCut(bytes, cuts).map((event) => event.event)).toEqual(['text.delta', 'turn.end']);
		}
	});

	it('ignores a byte order mark at the start', () => {
		const bytes = new Uint8Array([0xef, 0xbb, 0xbf, ...utf8.encode('data: x\n\n')]);
		expect(decodeCut(bytes, [1, 2])).toEqual([{ event: 'message', data: 'x' }]);
	});
});
