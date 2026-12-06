import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client.ts';
import type { ReplayReport, ReplayRequest } from '../api/types.ts';
import { message } from './fixtures.ts';
import { MASKED } from './message.ts';
import { ReplayFlow, entrySentence, outcomeSentence, replayRefusal, type ReplayApi } from './replay.svelte.ts';

function report(changes: Partial<ReplayReport> = {}, item: Partial<ReplayReport['item']> = {}): ReplayReport {
	return { dryRun: true, hash: 'hash-1', item: { messageId: 'ORD-7', flow: 'fulfil', step: 'ask-price', ...item }, ...changes };
}

function api(answers: (ReplayReport | Error)[] = []) {
	const calls: ReplayRequest[] = [];
	const replayTrace = vi.fn(async (_id: string, _trace: string, body: ReplayRequest) => {
		calls.push(body);
		const next = answers.shift() ?? report({ dryRun: body.dryRun, hash: body.dryRun ? 'hash-1' : 'hash-2' }, body.dryRun ? {} : { outcome: 'completed', traceId: 'trace-new', steps: 2 });
		if (next instanceof Error) throw next;
		return next;
	});
	return { api: { replayTrace } satisfies ReplayApi, calls, replayTrace };
}

function flow(edit: boolean, replayApi: ReplayApi) {
	return new ReplayFlow({ api: replayApi, integration: 'orders', traceId: 'trace-failed', state: 's7', from: 'ask-price', edit, input: message() });
}

describe('a replay', () => {
	it('cannot be confirmed without a dry run', async () => {
		const { api: replayApi, replayTrace } = api();
		const replay = flow(false, replayApi);
		expect(replay.canConfirm).toBe(false);
		expect(await replay.confirm()).toBe(false);
		expect(replayTrace).not.toHaveBeenCalled();
	});

	it('shows the dry run first, then sends its hash with the confirm', async () => {
		const { api: replayApi, calls } = api();
		const replay = flow(false, replayApi);
		expect(await replay.dryRun()).toBe(true);
		expect(calls[0]).toEqual({ state: 's7', timeoutMs: 30_000, from: 'ask-price', dryRun: true });
		expect(replay.phase).toBe('planned');
		expect(replay.canConfirm).toBe(true);
		expect(await replay.confirm()).toBe(true);
		expect(calls[1]).toEqual({ state: 's7', timeoutMs: 30_000, from: 'ask-price', dryRun: false, dryRunHash: 'hash-1' });
		expect(replay.phase).toBe('done');
		expect(replay.outcome?.item.traceId).toBe('trace-new');
		expect(outcomeSentence(replay.outcome!)).toBe('Replayed: it completed after 2 steps.');
	});

	it('is not confirmed when the dry run says it cannot be replayed', async () => {
		const { api: replayApi } = api([report({}, { error: 'values the history did not store: X-Attachment' })]);
		const replay = flow(false, replayApi);
		await replay.dryRun();
		expect(replay.canConfirm).toBe(false);
	});

	it('with corrections: starts from the input, sends only what differs, never ***', async () => {
		const { api: replayApi, calls } = api();
		const replay = flow(true, replayApi);
		const names = replay.headers.map((row) => row.name);
		expect(names).toEqual(['amount', 'Authorization', 'retries', 'X-Customer']);
		const auth = replay.headers.find((row) => row.name === 'Authorization')!;
		// A masked header is offered empty: its value is not known here.
		expect(auth).toMatchObject({ value: '', masked: true });
		expect(replay.corrected).toBe(false);

		const amount = replay.headers.find((row) => row.name === 'amount')!;
		replay.setHeader(amount.key, { value: '70' });
		replay.dropHeader(replay.headers.find((row) => row.name === 'X-Customer')!.key);
		const added = replay.addHeader();
		replay.setHeader(added, { name: 'X-Fixed', value: 'yes' });
		expect(replay.corrections).toEqual({ set: { amount: '70', 'X-Fixed': 'yes' }, unset: ['X-Customer'] });

		replay.setHeader(auth.key, { value: MASKED });
		expect(replay.valid).toBe(false);
		expect(replay.errors.headers.get(auth.key)).toContain('is not a value');
		expect(await replay.dryRun()).toBe(false);
		expect(calls).toHaveLength(0);

		replay.setHeader(auth.key, { value: 'Bearer new' });
		replay.replaceBody();
		// The raw text of the body, not its pretty-printed view.
		expect(replay.body).toBe('{"id":"ORD-7","amount":"seventy"}');
		replay.body = '{"id":"ORD-7","amount":70}';
		expect(await replay.dryRun()).toBe(true);
		expect(calls[0]).toEqual({
			state: 's7',
			timeoutMs: 30_000,
			from: 'ask-price',
			dryRun: true,
			set: { amount: '70', Authorization: 'Bearer new', 'X-Fixed': 'yes' },
			unset: ['X-Customer'],
			body: '{"id":"ORD-7","amount":70}'
		});
	});

	it('is not offered after a dry run that says it is skipped, nor after one that says it cannot be', async () => {
		const { api: replayApi } = api([report({}, { skipped: 'its last execution completed' })]);
		const replay = flow(false, replayApi);
		await replay.dryRun();
		expect(replay.canConfirm).toBe(false);
		expect(replay.refusal).toBe('It is not replayed: its last execution completed');
		expect(await replay.confirm()).toBe(false);
	});

	it('refuses before sending: a header both removed and set, and the id or metadata of the message', async () => {
		const { api: replayApi, calls } = api();
		const replay = flow(true, replayApi);
		const customer = replay.headers.find((row) => row.name === 'X-Customer')!;
		replay.dropHeader(customer.key);
		const again = replay.addHeader();
		replay.setHeader(again, { name: 'X-Customer', value: 'C-1' });
		expect(replay.errors.headers.get(again)).toBe('X-Customer is removed above and set here: keep one of the two.');
		replay.setHeader(again, { name: 'Message-Id', value: 'x' });
		expect(replay.errors.headers.get(again)).toContain("the message's id or metadata");
		replay.setHeader(again, { name: 'metadata.route', value: 'x' });
		expect(replay.errors.headers.get(again)).toContain("the message's id or metadata");
		replay.setHeader(again, { name: 'dif.route', value: 'x' });
		expect(replay.errors.headers.get(again)).toBeUndefined();
		expect(await replay.dryRun()).toBe(false);
		expect(calls).toHaveLength(0);
		replay.setHeader(again, { name: 'X-Fixed', value: 'x' });
		expect(replay.valid).toBe(true);
	});

	it('a correction after the dry run makes it stale: a new dry run is needed', async () => {
		const { api: replayApi } = api();
		const replay = flow(true, replayApi);
		await replay.dryRun();
		expect(replay.canConfirm).toBe(true);
		replay.setHeader(replay.headers[0]!.key, { value: '71' });
		expect(replay.planFresh).toBe(false);
		expect(replay.canConfirm).toBe(false);
		expect(await replay.confirm()).toBe(false);
	});

	it('refusals are explained: no-dry-run drops the plan, incomplete says why', async () => {
		const noDryRun = new ApiError({ title: 'Conflict', status: 409, code: 'no-dry-run' });
		const { api: replayApi } = api([report(), noDryRun]);
		const replay = flow(false, replayApi);
		await replay.dryRun();
		expect(await replay.confirm()).toBe(false);
		expect(replay.problemCode).toBe('no-dry-run');
		expect(replay.problem).toContain('Make the dry run again');
		expect(replay.plan).toBeUndefined();
		expect(replay.phase).toBe('editing');

		expect(replayRefusal({ title: 'Unprocessable', status: 422, code: 'incomplete' })).toContain('not whole');
	});

	it('says where it enters', () => {
		expect(entrySentence({ messageId: 'm', flow: 'fulfil', step: 'ask-price' })).toBe('It enters flow fulfil at step ask-price.');
		expect(entrySentence({ messageId: 'm', flow: 'fulfil', step: 'ask-price', after: true })).toBe('It continues in flow fulfil after step ask-price.');
		expect(outcomeSentence(report({ dryRun: false }, { outcome: 'pending' }))).toContain('goes on in the runtime');
	});
});
