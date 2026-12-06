import { describe, expect, it } from 'vitest';
import { message } from './fixtures.ts';
import {
	checkSandbox,
	headersText,
	instanceHistory,
	parseHeaders,
	prefillFrom,
	profileWarning,
	sandboxStepSentence,
	spanText,
	windowText
} from './forms.ts';

const NOW = new Date('2026-12-06T12:00:00Z');

describe('the tracing form', () => {
	it('warns that a new profile restarts the runtimes, and says nothing for the same one', () => {
		expect(profileWarning('all', 'all')).toBeUndefined();
		expect(profileWarning(undefined, 'off')).toBeUndefined();
		expect(profileWarning('all', 'marked')).toBe(
			'Setting it restarts every runtime of the integration, one instance at a time. What an instance recorded before stays readable while it lives.'
		);
		expect(profileWarning('all', 'off')).toContain('no longer readable');
	});

	it('says per instance how far back its history goes, its size, and whether recording stopped', () => {
		expect(windowText({ instance: 'a', bytes: 0, failed: false }, NOW)).toBe('It does not say how far back its history goes.');
		expect(windowText({ instance: 'a', oldest: '2026-12-06T09:00:00Z', bytes: 0, failed: false }, NOW)).toBe('Its history goes back 3 hours.');
		expect(windowText({ instance: 'a', oldest: '2026-12-06T11:20:00Z', bytes: 0, failed: false }, NOW)).toBe('Its history goes back 40 minutes.');
		expect(instanceHistory({ instance: 'a', oldest: '2026-12-06T11:59:30Z', bytes: 12_582_912, failed: true }, { maxBytes: 536_870_912 }, NOW)).toBe(
			'Its history goes back less than a minute. It holds 12 MiB of at most 512 MiB. Recording stopped: a write failed. It records nothing until the instance restarts.'
		);
		expect(spanText(86_400_000)).toBe('24 hours');
		expect(spanText(5 * 86_400_000)).toBe('5 days');
	});
});

describe('the sandbox form', () => {
	it('reads headers one per line, and says which line is wrong', () => {
		expect(parseHeaders('amount: 70\n\nX-Customer:  C-42 ')).toEqual({ headers: { amount: '70', 'X-Customer': 'C-42' }, errors: [] });
		const wrong = parseHeaders('amount 70\nbad name: x\namount: 1\namount: 2');
		expect(wrong.errors.map((error) => error.line)).toEqual([1, 2, 4]);
		expect(wrong.errors[0]!.message).toBe('Line 1 is not "Name: value".');
		expect(headersText({ a: '1', b: '2' })).toBe('a: 1\nb: 2');
	});

	it('makes the request: the draft or a version, headers and body only when given', () => {
		expect(checkSandbox({ flow: 'intake', revision: 'draft', headers: '', body: '' })).toEqual({ request: { flow: 'intake' }, errors: {} });
		expect(checkSandbox({ flow: 'intake', revision: '3', headers: 'amount: 70', body: '73' })).toEqual({
			request: { flow: 'intake', version: 3, headers: { amount: '70' }, body: '73' },
			errors: {}
		});
		const wrong = checkSandbox({ flow: ' ', revision: 'x', headers: 'nope', body: '' });
		expect(wrong.request).toBeUndefined();
		expect(Object.keys(wrong.errors).sort()).toEqual(['flow', 'headers', 'revision']);
		expect(checkSandbox({ flow: 'a', revision: 'draft', headers: '', body: 'x'.repeat(1024 * 1024 + 1) }).errors.body).toBe('A body is at most 1 MiB.');
	});

	it('is prefilled from an opened input, without a masked header, saying what was left', () => {
		const prefill = prefillFrom(message({ incomplete: ['X-Attachment'] }));
		expect(prefill.headers).toBe('amount: seventy\nretries: 2\nX-Customer: C-42');
		expect(prefill.headers).not.toContain('***');
		expect(prefill.body).toBe('{"id":"ORD-7","amount":"seventy"}');
		expect(prefill.left).toEqual([
			'Authorization: masked, its value is not known here.',
			'tags, X-Attachment: left out by the history, cut, or not text.'
		]);
		expect(prefillFrom(message({ bodyType: 'base64', body: 'AA' })).left).toContain('The body: it is not whole text here (cut, left out, or binary).');
	});

	it('says what a step did', () => {
		expect(sandboxStepSentence({ step: 'amount', kind: 'action', headersSet: { amount: '73' }, bodyBefore: '73', bodyAfter: '73' })).toBe('set amount');
		expect(sandboxStepSentence({ step: 'make', kind: 'action', bodyBefore: '73', bodyAfter: '{}' })).toBe('changed the body');
		expect(sandboxStepSentence({ step: 'x', kind: 'action', error: 'boom', headersRemoved: ['a'] })).toBe('failed: boom; removed a');
		expect(sandboxStepSentence({ step: 'x', kind: 'sink' })).toBe('changed nothing');
	});
});
