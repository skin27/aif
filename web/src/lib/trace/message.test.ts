import { describe, expect, it } from 'vitest';
import { message } from './fixtures.ts';
import {
	MASKED,
	bodyView,
	cutSentence,
	editableBody,
	editableHeaders,
	headerRows,
	lineDiff,
	lockedHeaders,
	messageDiff,
	messageNotes,
	replayable
} from './message.ts';

describe('the headers of a message', () => {
	it('are listed by name with their type; a masked one is said to be masked', () => {
		const rows = headerRows(message());
		expect(rows.map((row) => row.name)).toEqual(['amount', 'Authorization', 'retries', 'tags', 'X-Customer']);
		expect(rows.find((row) => row.name === 'Authorization')).toMatchObject({ value: MASKED, masked: true });
		expect(rows.find((row) => row.name === 'retries')).toMatchObject({ value: '2', type: 'number', masked: false });
		expect(rows.find((row) => row.name === 'tags')).toMatchObject({ value: '["a","b"]', type: 'list' });
	});

	it('list a value the history did not store, without a value, and a cut one with its cut', () => {
		const rows = headerRows(
			message({
				headers: { amount: '7', note: 'abc' },
				masked: [],
				incomplete: ['X-Attachment'],
				truncated: [{ key: 'note', size: 300_000, kept: 3 }]
			})
		);
		expect(rows.find((row) => row.name === 'X-Attachment')).toEqual({ name: 'X-Attachment', type: 'text', masked: false, incomplete: true });
		expect(rows.find((row) => row.name === 'note')?.cut).toEqual({ key: 'note', size: 300_000, kept: 3 });
	});

	it('never offer *** as a value to edit; masked, left out, cut and structured ones are locked with why', () => {
		const input = message({ incomplete: ['X-Attachment'] });
		const editable = editableHeaders(input);
		expect(editable).toEqual({ amount: 'seventy', retries: '2', 'X-Customer': 'C-42' });
		expect(Object.values(editable)).not.toContain(MASKED);
		// A header that reads *** is masked even when the list forgot it.
		expect(editableHeaders(message({ masked: [] }))).not.toHaveProperty('Authorization');
		expect(lockedHeaders(input).map((locked) => locked.name)).toEqual(['Authorization', 'tags', 'X-Attachment']);
	});

	it("never offer the message's id or metadata to edit, as DIF's history lists them among the headers", () => {
		const input = message({
			headers: { 'Message-Id': 'm-1', 'Correlation-Id': 'm-1', 'metadata.trail': 'flow:a', orderId: 'PO-5' },
			masked: []
		});
		expect(editableHeaders(input)).toEqual({ 'Correlation-Id': 'm-1', orderId: 'PO-5' });
		expect(lockedHeaders(input)).toEqual([
			{ name: 'Message-Id', why: "the message's id or metadata: a replay keeps it" },
			{ name: 'metadata.trail', why: "the message's id or metadata: a replay keeps it" }
		]);
	});
});

describe('the body of a message', () => {
	it('JSON is pretty-printed', () => {
		const view = bodyView(message());
		expect(view).toMatchObject({ kind: 'json', label: 'JSON', pretty: true });
		expect(view.text).toBe('{\n  "id": "ORD-7",\n  "amount": "seventy"\n}');
	});

	it('text is shown as it is, and text that is JSON is pretty-printed and says so', () => {
		expect(bodyView(message({ bodyType: 'string', body: 'hello <b>there</b>' }))).toMatchObject({ kind: 'text', label: 'Text', text: 'hello <b>there</b>' });
		expect(bodyView(message({ bodyType: 'string', body: '{"a":1}' }))).toMatchObject({ kind: 'json', label: 'Text, shown as JSON', text: '{\n  "a": 1\n}' });
	});

	it('base64 is labelled and left encoded; bytes are text; none is none', () => {
		expect(bodyView(message({ bodyType: 'base64', body: 'AAEC' }))).toMatchObject({ kind: 'base64', label: 'Base64 (binary, shown encoded)', text: 'AAEC' });
		expect(bodyView(message({ bodyType: 'bytes', body: 'raw' }))).toMatchObject({ kind: 'bytes', label: 'Bytes, shown as text', text: 'raw' });
		const none = message({ bodyType: 'none' });
		delete none.body;
		expect(bodyView(none)).toMatchObject({ kind: 'none', label: 'No body', text: '' });
	});

	it('a body left out by the history is said so; a cut one says how much is shown, and is not parsed', () => {
		expect(bodyView(message({ incomplete: ['body'] }))).toMatchObject({ kind: 'incomplete', label: 'Left out' });
		const cut = bodyView(message({ bodyType: 'string', body: '{"a":', truncated: [{ key: 'body', size: 300_000, kept: 5 }] }));
		expect(cut).toMatchObject({ kind: 'text', text: '{"a":', cut: { kept: 5 } });
		expect(cutSentence({ key: 'body', size: 300_000, kept: 4096 })).toBe('Cut: the first 4 KiB of 293 KiB are shown.');
		expect(cutSentence({ key: 'body', size: 300_000, kept: 0 })).toBe('Left out of the answer: 293 KiB, too large to show.');
	});

	it('is edited from its text only when it is whole text', () => {
		expect(editableBody(message())).toBe('{"id":"ORD-7","amount":"seventy"}');
		expect(editableBody(message({ bodyType: 'string', body: '{"a": 1}' }))).toBe('{"a": 1}');
		expect(editableBody(message({ bodyType: 'base64', body: 'AA' }))).toBeUndefined();
		expect(editableBody(message({ incomplete: ['body'] }))).toBeUndefined();
		expect(editableBody(message({ bodyType: 'string', body: 'abc', truncated: [{ key: 'body', size: 9, kept: 3 }] }))).toBeUndefined();
	});
});

describe('what is not whole about a message', () => {
	it('is said in words: masked, incomplete, truncated', () => {
		const notes = messageNotes(message({ incomplete: ['X-Attachment'], truncated: [{ key: 'body', size: 2048, kept: 1024 }] }));
		expect(notes).toHaveLength(3);
		expect(notes[0]).toBe('Masked: Authorization is a credential and reads ***. The real value is never shown or sent back.');
		expect(notes[1]).toContain('Incomplete: the history did not store X-Attachment');
		expect(notes[1]).toContain('cannot be replayed');
		expect(notes[2]).toBe('Truncated: body (1 KiB of 2 KiB) is cut here.');
		expect(messageNotes(message({ masked: [], headers: {} }))).toEqual([]);
		expect(replayable(message({ incomplete: ['X-Attachment'] }))).toBe(false);
		expect(replayable(message())).toBe(true);
	});
});

describe('the diff of input and output', () => {
	it('names the headers added, removed and changed, and diffs the body by line', () => {
		const before = message({ headers: { amount: 'seventy', gone: 'x' }, masked: [] });
		const after = message({ headers: { amount: '70', approved: 'true' }, masked: [], body: { id: 'ORD-7', amount: 70 } });
		const diff = messageDiff(before, after);
		expect(diff.headers).toEqual([
			{ name: 'amount', change: 'changed', before: 'seventy', after: '70' },
			{ name: 'approved', change: 'added', after: 'true' },
			{ name: 'gone', change: 'removed', before: 'x' }
		]);
		expect(diff.body?.filter((line) => line.op !== 'equal')).toEqual([
			{ op: 'remove', text: '  "amount": "seventy"', oldLine: 3 },
			{ op: 'add', text: '  "amount": 70', newLine: 3 }
		]);
		expect(diff.same).toBe(false);
		expect(messageDiff(before, before).same).toBe(true);
	});

	it('does not compare a body left out', () => {
		const diff = messageDiff(message(), message({ incomplete: ['body'] }));
		expect(diff.body).toBeUndefined();
		expect(diff.bodyNote).toContain('left one of them out');
	});

	it('is a plain line diff', () => {
		expect(lineDiff('a\nb\nc', 'a\nx\nc')).toEqual([
			{ op: 'equal', text: 'a', oldLine: 1, newLine: 1 },
			{ op: 'remove', text: 'b', oldLine: 2 },
			{ op: 'add', text: 'x', newLine: 2 },
			{ op: 'equal', text: 'c', oldLine: 3, newLine: 3 }
		]);
	});
});
