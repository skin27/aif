// Executions and messages shared by the unit tests of trace mode. Not part of the app.

import type { Trace, TraceMessage, TraceSummary, TraceTransition } from '../api/types.ts';

export function summary(id: string, changes: Partial<TraceSummary> = {}): TraceSummary {
	return {
		id,
		instance: 'orders-v1-a',
		messageId: `msg-${id}`,
		flow: 'intake',
		status: 'completed',
		endedAt: '2026-12-06T10:00:00Z',
		...changes
	};
}

function t(state: string, flow: string, step: string | undefined, status: string, time: string, extra: Partial<TraceTransition> = {}): TraceTransition {
	const out: TraceTransition = { state, flow, status, time, ...extra };
	if (step) out.step = step;
	return out;
}

/**
 * An order that went through intake to fulfil, which asked price over a
 * flow link and failed at ask-price; then a replay of it, which completed.
 */
export function failedOrder(): Trace {
	return {
		id: 'trace-failed',
		instance: 'orders-v1-a',
		messageId: 'ORD-7',
		status: 'failed',
		truncated: false,
		transitions: [
			t('s1', 'intake', 'tick', 'received', '2026-12-06T10:00:00.000Z', { exec: 's1' }),
			t('s2', 'intake', 'amount', 'completed', '2026-12-06T10:00:00.001Z', { exec: 's1', parent: 's1', durationMs: 1 }),
			t('s3', 'intake', 'make-order', 'completed', '2026-12-06T10:00:00.002Z', { exec: 's1', parent: 's2', durationMs: 2 }),
			t('s4', 'intake', 'by-amount', 'routed', '2026-12-06T10:00:00.004Z', { exec: 's1', parent: 's3', link: 1 }),
			t('s5', 'intake', 'to-fulfil', 'completed', '2026-12-06T10:00:00.005Z', { exec: 's1', parent: 's4', durationMs: 1 }),
			t('s6', 'intake', undefined, 'exchange.completed', '2026-12-06T10:00:00.006Z', { exec: 's1', parent: 's5' }),
			t('s7', 'fulfil', 'next', 'received', '2026-12-06T10:00:00.010Z', { exec: 's7', parent: 's5' }),
			t('s8', 'price', 'in', 'received', '2026-12-06T10:00:00.011Z', { exec: 's7', parent: 's7' }),
			t('s9', 'price', 'total', 'failed', '2026-12-06T10:00:00.012Z', { exec: 's7', parent: 's8', durationMs: 3, error: 'jq: "seventy" is not a number' }),
			t('s10', 'fulfil', 'ask-price', 'failed', '2026-12-06T10:00:00.011Z', { exec: 's7', parent: 's7', durationMs: 5, error: 'flowlink price: step total: jq: "seventy" is not a number' }),
			t('s11', 'fulfil', undefined, 'exchange.failed', '2026-12-06T10:00:00.017Z', { exec: 's7', parent: 's10' }),
			// A replay of it: another run of the message.
			t('s20', 'fulfil', 'ask-price', 'replayed', '2026-12-06T10:05:00.000Z', { exec: 's20', parent: 's7' }),
			t('s21', 'fulfil', 'ask-price', 'completed', '2026-12-06T10:05:00.001Z', { exec: 's20', parent: 's20', durationMs: 4 }),
			t('s22', 'fulfil', 'done', 'completed', '2026-12-06T10:05:00.006Z', { exec: 's20', parent: 's21', durationMs: 1 })
		]
	};
}

export function message(changes: Partial<TraceMessage> = {}): TraceMessage {
	return {
		headers: { amount: 'seventy', Authorization: '***', 'X-Customer': 'C-42', retries: 2, tags: ['a', 'b'] },
		body: { id: 'ORD-7', amount: 'seventy' },
		bodyType: 'json',
		masked: ['Authorization'],
		incomplete: [],
		truncated: [],
		...changes
	};
}
