import { describe, expect, it } from 'vitest';
import { summary } from './fixtures.ts';
import {
	appendGap,
	appendTrace,
	cleanFilter,
	filterActive,
	formatBytes,
	formatDuration,
	gapSentence,
	instanceSentence,
	matchesFilter,
	mergeList,
	sameFilter,
	silentOf,
	traceProblemOf,
	type TraceRow
} from './list.ts';

const ids = (rows: TraceRow[]) => rows.map((row) => (row.kind === 'trace' ? row.trace.id : `gap:${row.gap.instance}`));

describe('the list', () => {
	it('merges a read newest first, keeping each execution once as the newest answer says it', () => {
		const rows = mergeList([], [summary('a', { endedAt: '2026-12-06T10:00:01Z' }), summary('b', { endedAt: '2026-12-06T10:00:03Z' })]);
		expect(ids(rows)).toEqual(['b', 'a']);
		const again = mergeList(rows, [summary('a', { endedAt: '2026-12-06T10:00:01Z', status: 'failed' }), summary('c', { endedAt: '2026-12-06T10:00:02Z' })]);
		expect(ids(again)).toEqual(['b', 'c', 'a']);
		expect(again.find((row) => row.kind === 'trace' && row.trace.id === 'a')).toMatchObject({ trace: { status: 'failed' } });
	});

	it('appends what the stream sends in its place by time, by id', () => {
		let rows = mergeList([], [summary('a', { endedAt: '2026-12-06T10:00:01Z' })]);
		rows = appendTrace(rows, summary('b', { endedAt: '2026-12-06T10:00:05Z' }), {});
		expect(ids(rows)).toEqual(['b', 'a']);
		// One the list has is replaced, not added twice.
		rows = appendTrace(rows, summary('b', { endedAt: '2026-12-06T10:00:05Z', status: 'failed' }), {});
		expect(ids(rows)).toEqual(['b', 'a']);
		expect(rows[0]).toMatchObject({ trace: { status: 'failed' } });
		// One that ended before others arrives late, and goes where it belongs.
		rows = appendTrace(rows, summary('c', { endedAt: '2026-12-06T10:00:03Z' }), {});
		expect(ids(rows)).toEqual(['b', 'c', 'a']);
	});

	it('keeps a gap where it happened, also after the list is read again', () => {
		let rows = mergeList([], [summary('a', { endedAt: '2026-12-06T10:00:01Z' })]);
		rows = appendGap(rows, { instance: 'orders-v1-a', reason: 'expired' }, '2026-12-06T10:00:02Z', 1);
		rows = appendTrace(rows, summary('b', { endedAt: '2026-12-06T10:00:03Z' }), {});
		expect(ids(rows)).toEqual(['b', 'gap:orders-v1-a', 'a']);
		const read = mergeList(rows, [summary('a', { endedAt: '2026-12-06T10:00:01Z' }), summary('b', { endedAt: '2026-12-06T10:00:03Z' })]);
		expect(ids(read)).toEqual(['b', 'gap:orders-v1-a', 'a']);
		expect(gapSentence({ instance: 'orders-v1-a', reason: 'behind' })).toBe(
			'Some executions of instance orders-v1-a may be missing here: it records faster than the live list can follow, so the list skipped ahead.'
		);
		expect(gapSentence({ instance: 'orders-v1-a', reason: 'replaced' })).toBe(
			'Some executions of instance orders-v1-a may be missing here: the instance is gone or new.'
		);
	});

	it('filters what the stream sends by the message id, which the stream does not', () => {
		const rows = appendTrace([], summary('a', { messageId: 'ORD-1' }), { message: 'ORD-2' });
		expect(rows).toEqual([]);
		expect(matchesFilter(summary('a', { messageId: 'ORD-2' }), { message: ' ORD-2 ' })).toBe(true);
		expect(matchesFilter(summary('a', { status: 'failed' }), { status: 'completed' })).toBe(false);
		expect(matchesFilter(summary('a', { flow: 'intake', failedAt: 'fulfil/ask-price' }), { flow: 'fulfil' })).toBe(true);
		expect(matchesFilter(summary('a', { flow: 'intake' }), { flow: 'review' })).toBe(false);
	});

	it('cleans and compares filters', () => {
		expect(cleanFilter({ flow: '  ', step: ' tick ', message: '' })).toEqual({ step: 'tick' });
		expect(sameFilter({ flow: 'a ' }, { flow: 'a' })).toBe(true);
		expect(sameFilter({ flow: 'a' }, { status: 'failed' })).toBe(false);
		expect(filterActive({ flow: ' ' })).toBe(false);
		expect(filterActive({ status: 'failed' })).toBe(true);
	});

	it('does not call an instance silent when the trace profile explains its missing history', () => {
		const instances = [
			{ instance: 'a', answered: false, reason: 'no-history' as const },
			{ instance: 'b', answered: false, reason: 'timeout' as const },
			{ instance: 'c', answered: true }
		];
		expect(silentOf(instances, 'all')).toEqual({ unexplained: instances.slice(0, 2) });
		const off = silentOf(instances, 'off');
		expect(off.unexplained).toEqual([instances[1]]);
		expect(off.note).toContain('Tracing is off');
		expect(silentOf(instances, 'marked').note).toContain('history: true');
		expect(silentOf([instances[1]!], 'off')).toEqual({ unexplained: [instances[1]] });
	});

	it('says plainly which instances did not answer', () => {
		expect(instanceSentence({ instance: 'pricing-v2-b', answered: false, reason: 'timeout' })).toBe('Instance pricing-v2-b did not answer within 5 seconds.');
		expect(instanceSentence({ instance: 'x', answered: false, reason: 'no-history' })).toContain('keeps no history');
		expect(instanceSentence({ instance: 'x', answered: false })).toBe('Instance x did not answer.');
	});
});

describe('what cannot be had', () => {
	it('is a state with words, not an error', () => {
		expect(traceProblemOf({ title: 'Gone', status: 410, code: 'expired' })).toMatchObject({ kind: 'expired', title: 'Expired', retry: false });
		expect(traceProblemOf({ title: 'Gone', status: 410, code: 'instance-gone' })).toMatchObject({ kind: 'instance-gone', retry: false });
		expect(traceProblemOf({ title: 'Slow', status: 503, code: 'trace-timeout' })).toMatchObject({ kind: 'searching', title: 'Still searching', retry: true });
		expect(traceProblemOf({ title: 'Down', status: 503, code: 'instance-unavailable' })).toMatchObject({ kind: 'instance-unavailable', retry: true });
		// The Factory's detail is shown: why the instance could not be asked.
		expect(
			traceProblemOf({ title: 'Down', status: 503, code: 'instance-unavailable', detail: 'The Factory reaches its runtimes through the API server proxy.' }).detail
		).toBe('The instance that holds it could not be asked now. The Factory reaches its runtimes through the API server proxy.');
		expect(traceProblemOf({ title: 'Forbidden', status: 403, code: 'forbidden', detail: 'needs access to payloads' }, 'message')).toMatchObject({ kind: 'no-access' });
		expect(traceProblemOf({ title: 'Forbidden', status: 403, code: 'forbidden', detail: 'needs the role viewer' })).toMatchObject({ kind: 'forbidden' });
		expect(traceProblemOf({ title: 'Oops', status: 500 })).toMatchObject({ kind: 'other', retry: true });
	});

	it('reads times and sizes short', () => {
		expect(formatDuration(0.4)).toBe('<1 ms');
		expect(formatDuration(12.4)).toBe('12 ms');
		expect(formatDuration(1234)).toBe('1.2 s');
		expect(formatDuration(184_000)).toBe('3 min 4 s');
		expect(formatDuration(undefined)).toBe('–');
		expect(formatBytes(512)).toBe('512 B');
		expect(formatBytes(4096)).toBe('4 KiB');
		expect(formatBytes(536_870_912)).toBe('512 MiB');
	});
});
