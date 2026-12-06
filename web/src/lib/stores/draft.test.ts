import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, type Api } from '../api/client.ts';
import type { Draft, Edit, VersionDetail } from '../api/types.ts';
import { deferred } from '../testing.ts';
import { DraftStore, saveConflictKind } from './draft.svelte.ts';

type DraftApi = Pick<Api, 'getDraft' | 'putDraft' | 'editDraft' | 'saveDraft' | 'discardDraft'>;

function draftOf(source: string, changes: Partial<Draft> = {}): Draft {
	return {
		baseVersion: 1,
		source,
		validation: { valid: true, diagnostics: [], checkedAt: '2026-12-05T12:00:00Z' },
		updatedAt: '2026-12-05T12:00:00Z',
		...changes
	};
}

function edit(value: number): Edit {
	return { op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value };
}

function api(overrides: Partial<DraftApi> = {}): DraftApi {
	return {
		getDraft: vi.fn(async () => undefined),
		putDraft: vi.fn(async (_id, body) => draftOf(body.source)),
		editDraft: vi.fn(async () => draftOf('edited')),
		saveDraft: vi.fn(async () => ({ number: 2 }) as VersionDetail),
		discardDraft: vi.fn(async () => undefined),
		...overrides
	};
}

const problem = (status: number, title: string, extra = {}) => new ApiError({ status, title, ...extra });

describe('the draft', () => {
	it('is none when the Factory has none', async () => {
		const store = new DraftStore('orders', api());
		await store.load();

		expect(store.loaded).toBe(true);
		expect(store.draft).toBeUndefined();
	});

	it('runs one request at a time and applies the answers in the order of the requests', async () => {
		const first = deferred<Draft>();
		const second = deferred<Draft>();
		const answers = [first, second];
		const editDraft = vi.fn(() => answers.shift()!.promise);
		const store = new DraftStore('orders', api({ editDraft }));

		const a = store.edit([edit(1)], 1);
		const b = store.edit([edit(2)], 1);
		await Promise.resolve();
		// The second waits for the first.
		expect(editDraft).toHaveBeenCalledTimes(1);
		expect(store.pending).toBe(2);
		expect(store.busy).toBe(true);

		first.resolve(draftOf('one'));
		await a;
		expect(store.draft?.source).toBe('one');
		expect(editDraft).toHaveBeenCalledTimes(2);

		second.resolve(draftOf('two'));
		await b;
		expect(store.draft?.source).toBe('two');
		expect(store.pending).toBe(0);
	});

	it('makes a draft from the base version only when it has none, as of when the request runs', async () => {
		const first = deferred<Draft>();
		const editDraft = vi.fn<DraftApi['editDraft']>().mockReturnValueOnce(first.promise).mockResolvedValue(draftOf('two'));
		const store = new DraftStore('orders', api({ editDraft }));

		const a = store.edit([edit(1)], 3);
		const b = store.edit([edit(2)], 3);
		first.resolve(draftOf('one'));
		await Promise.all([a, b]);

		expect(editDraft.mock.calls.map(([, body]) => body)).toEqual([{ edits: [edit(1)], baseVersion: 3 }, { edits: [edit(2)] }]);
	});

	it('goes on with the next request after one that failed', async () => {
		const editDraft = vi
			.fn<DraftApi['editDraft']>()
			.mockRejectedValueOnce(problem(422, 'No such step'))
			.mockResolvedValue(draftOf('two'));
		const store = new DraftStore('orders', api({ editDraft }));

		const [a, b] = await Promise.all([store.edit([edit(1)]), store.edit([edit(2)])]);

		expect([a, b]).toEqual([false, true]);
		expect(store.draft?.source).toBe('two');
		// The problem of the first is gone with the success of the second.
		expect(store.problem).toBeUndefined();
	});

	it('keeps the draft as it was when an edit is refused with 422, and says why', async () => {
		const editDraft = vi.fn<DraftApi['editDraft']>().mockResolvedValueOnce(draftOf('one')).mockRejectedValueOnce(
			problem(422, 'No such step', { detail: 'The draft has no step "nope".' })
		);
		const store = new DraftStore('orders', api({ editDraft }));
		await store.edit([edit(1)]);

		expect(await store.edit([edit(2)])).toBe(false);

		expect(store.draft?.source).toBe('one');
		expect(store.problem).toMatchObject({ action: 'edit', kind: 'refused', status: 422, title: 'No such step', detail: 'The draft has no step "nope".' });
	});

	it('says that a draft which does not parse cannot be edited (409)', async () => {
		const store = new DraftStore('orders', api({ editDraft: vi.fn().mockRejectedValue(problem(409, 'The draft does not parse')) }));

		await store.edit([edit(1)]);

		expect(store.problem).toMatchObject({ action: 'edit', kind: 'invalid', status: 409 });
	});

	it('replaces the source, with the base version only when there is no draft', async () => {
		const putDraft = vi.fn<DraftApi['putDraft']>(async (_id, body) => draftOf(body.source));
		const store = new DraftStore('orders', api({ putDraft }));

		await store.putSource('flow a {}', 2);
		await store.putSource('flow b {}', 2);

		expect(putDraft.mock.calls.map(([, body]) => body)).toEqual([{ source: 'flow a {}', baseVersion: 2 }, { source: 'flow b {}' }]);
		expect(store.draft?.source).toBe('flow b {}');
	});
});

describe('saving', () => {
	it('answers the new version and has no draft any more', async () => {
		const saveDraft = vi.fn<DraftApi['saveDraft']>(async () => ({ number: 2 }) as VersionDetail);
		const store = new DraftStore('orders', api({ saveDraft, getDraft: vi.fn(async () => draftOf('d')) }));
		await store.load();

		const version = await store.save('Slower');

		expect(version?.number).toBe(2);
		expect(saveDraft).toHaveBeenCalledWith('orders', { message: 'Slower' });
		expect(store.draft).toBeUndefined();
	});

	it('sends no message when there is none', async () => {
		const saveDraft = vi.fn<DraftApi['saveDraft']>(async () => ({ number: 2 }) as VersionDetail);
		await new DraftStore('orders', api({ saveDraft })).save();

		expect(saveDraft).toHaveBeenCalledWith('orders', {});
	});

	it('tells a stale base from a draft that does not differ on a 409 by its code, and keeps the draft', async () => {
		const stale = problem(409, 'Conflict', { detail: 'Version 3 was saved since.', code: 'stale-base' });
		const same = problem(409, 'Conflict', { code: 'no-change' });
		const saveDraft = vi.fn<DraftApi['saveDraft']>().mockRejectedValueOnce(stale).mockRejectedValueOnce(same);
		const store = new DraftStore('orders', api({ saveDraft, getDraft: vi.fn(async () => draftOf('d')) }));
		await store.load();

		expect(await store.save()).toBeUndefined();
		expect(store.problem).toMatchObject({ action: 'save', kind: 'stale', status: 409, detail: 'Version 3 was saved since.' });
		expect(store.draft?.source).toBe('d');

		await store.save();
		expect(store.problem).toMatchObject({ action: 'save', kind: 'unchanged' });
	});

	it('carries the diagnostics of a 422', async () => {
		const diagnostics = [{ severity: 'error' as const, code: 'unknown-option', message: 'log: unknown option level', flow: 'fulfil', step: 'done', option: 'level' }];
		const store = new DraftStore('orders', api({ saveDraft: vi.fn().mockRejectedValue(problem(422, 'The draft does not pass validation', { diagnostics })) }));

		await store.save();

		expect(store.problem).toMatchObject({ action: 'save', kind: 'invalid', diagnostics });
	});

	it('has no draft after a 404 with code no-draft on save: it is gone', async () => {
		const store = new DraftStore(
			'orders',
			api({ saveDraft: vi.fn().mockRejectedValue(problem(404, 'Not Found', { code: 'no-draft' })), getDraft: vi.fn(async () => draftOf('d')) })
		);
		await store.load();

		await store.save();

		expect(store.draft).toBeUndefined();
		expect(store.problem).toMatchObject({ kind: 'refused', status: 404, code: 'no-draft' });
	});

	it('shows a workbench that took too long like any 503, with its detail, and keeps the draft', async () => {
		const slow = problem(503, 'Service Unavailable', { detail: 'The workbench took too long with this document.', code: 'workbench-timeout' });
		const store = new DraftStore('orders', api({ saveDraft: vi.fn().mockRejectedValue(slow), getDraft: vi.fn(async () => draftOf('d')) }));
		await store.load();

		expect(await store.save()).toBeUndefined();
		expect(store.problem).toMatchObject({
			action: 'save',
			kind: 'refused',
			status: 503,
			detail: 'The workbench took too long with this document.',
			code: 'workbench-timeout'
		});
		expect(store.draft?.source).toBe('d');
	});

	it('reads the kind of a conflict from its code, never from its words', () => {
		expect(saveConflictKind({ status: 409, title: 'Conflict', code: 'stale-base' })).toBe('stale');
		expect(saveConflictKind({ status: 409, title: 'Conflict', code: 'no-change' })).toBe('unchanged');
		expect(saveConflictKind({ status: 409, title: 'The draft does not differ from its base version' })).toBe('refused');
	});

	it('queues a save behind an edit on its way, and is saving until it is done', async () => {
		const held = deferred<Draft>();
		const order: string[] = [];
		const store = new DraftStore(
			'orders',
			api({
				editDraft: vi.fn(async () => {
					order.push('edit');
					return held.promise;
				}),
				saveDraft: vi.fn(async () => {
					order.push('save');
					return { number: 2 } as VersionDetail;
				})
			})
		);

		const editing = store.edit([edit(5)], 1);
		const saving = store.save();
		expect(store.saving).toBe(true);
		await Promise.resolve();
		expect(order).toEqual(['edit']);
		held.resolve(draftOf('five'));
		expect((await saving)?.number).toBe(2);
		await editing;

		expect(order).toEqual(['edit', 'save']);
		expect(store.saving).toBe(false);
	});
});

describe('discarding', () => {
	it('has no draft after it, and keeps it when it was refused', async () => {
		const discardDraft = vi.fn<DraftApi['discardDraft']>().mockRejectedValueOnce(problem(503, 'Down')).mockResolvedValue(undefined);
		const store = new DraftStore('orders', api({ discardDraft, getDraft: vi.fn(async () => draftOf('d')) }));
		await store.load();

		expect(await store.discard()).toBe(false);
		expect(store.draft?.source).toBe('d');
		expect(store.problem).toMatchObject({ action: 'discard', title: 'Down' });

		expect(await store.discard()).toBe(true);
		expect(store.draft).toBeUndefined();
		expect(store.problem).toBeUndefined();
	});

	it('runs after the edits made before it', async () => {
		const held = deferred<Draft>();
		const order: string[] = [];
		const store = new DraftStore(
			'orders',
			api({
				editDraft: vi.fn(async () => {
					order.push('edit');
					return held.promise;
				}),
				discardDraft: vi.fn(async () => {
					order.push('discard');
				})
			})
		);

		const editing = store.edit([edit(1)]);
		const discarding = store.discard();
		await Promise.resolve();
		expect(order).toEqual(['edit']);
		held.resolve(draftOf('one'));
		await Promise.all([editing, discarding]);

		expect(order).toEqual(['edit', 'discard']);
		expect(store.draft).toBeUndefined();
	});
});

describe('a read that failed', () => {
	beforeEach(() => {
		vi.useFakeTimers();
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it('is tried again after a growing wait until the store knows, and a draft it hid is shown', async () => {
		const down = problem(503, 'Service Unavailable', { detail: 'The workbench cannot be reached.', code: 'workbench-unavailable' });
		const getDraft = vi.fn<DraftApi['getDraft']>().mockRejectedValueOnce(down).mockRejectedValueOnce(down).mockResolvedValue(draftOf('there'));
		const store = new DraftStore('orders', api({ getDraft }), { retry: { first: 1000, longest: 8000 } });

		await store.load();
		expect(store.loaded).toBe(false);
		expect(store.draft).toBeUndefined();
		expect(store.problem).toMatchObject({ action: 'load', status: 503, code: 'workbench-unavailable' });

		await vi.advanceTimersByTimeAsync(1000);
		expect(getDraft).toHaveBeenCalledTimes(2);
		await vi.advanceTimersByTimeAsync(1999);
		expect(getDraft).toHaveBeenCalledTimes(2);
		await vi.advanceTimersByTimeAsync(1);

		expect(getDraft).toHaveBeenCalledTimes(3);
		expect(store.loaded).toBe(true);
		expect(store.draft?.source).toBe('there');
		expect(store.problem).toBeUndefined();
	});

	it('is tried again at once on retry, and on a sign of life only once its wait is over', async () => {
		const getDraft = vi.fn<DraftApi['getDraft']>().mockRejectedValueOnce(problem(503, 'Down')).mockResolvedValue(undefined);
		const store = new DraftStore('orders', api({ getDraft }), { retry: { first: 5000, longest: 5000 } });
		await store.load();

		store.loadIfDue();
		await vi.advanceTimersByTimeAsync(0);
		expect(getDraft).toHaveBeenCalledTimes(1);

		await store.retry();
		expect(getDraft).toHaveBeenCalledTimes(2);
		expect(store.loaded).toBe(true);
		store.loadIfDue();
		expect(getDraft).toHaveBeenCalledTimes(2);
	});

	it('is not tried again for a missing integration', async () => {
		const getDraft = vi.fn<DraftApi['getDraft']>().mockRejectedValue(problem(404, 'Integration not found'));
		const store = new DraftStore('nope', api({ getDraft }));
		await store.load();

		await vi.advanceTimersByTimeAsync(60_000);
		expect(getDraft).toHaveBeenCalledTimes(1);
	});
});

describe('after close', () => {
	it('an answer that arrives changes nothing', async () => {
		const held = deferred<Draft>();
		const store = new DraftStore('orders', api({ editDraft: vi.fn(() => held.promise) }));

		const editing = store.edit([edit(1)]);
		store.close();
		held.resolve(draftOf('late'));
		await editing;

		expect(store.draft).toBeUndefined();
	});
});
