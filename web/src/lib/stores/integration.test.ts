import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, type Api } from '../api/client.ts';
import type { IntegrationDetail, VersionDetail, VersionSummary } from '../api/types.ts';
import { summaryOf } from '../testing.ts';
import { CatalogStore } from './catalog.svelte.ts';
import { IntegrationStore } from './integration.svelte.ts';
import { NotesStore } from './notes.svelte.ts';

type IntegrationApi = Pick<Api, 'getIntegration' | 'listVersions' | 'getVersion' | 'deploy'>;

function detail(changes: Partial<IntegrationDetail> = {}): IntegrationDetail {
	return { ...summaryOf('orders'), flows: [], instances: [], createdAt: '2026-12-01T00:00:00Z', ...changes };
}

function version(number: number, deployed = false): VersionSummary {
	return { number, createdAt: '2026-12-05T12:00:00Z', author: 'human', flowCount: 4, sha256: 'x', deployed };
}

function api(overrides: Partial<IntegrationApi> = {}): IntegrationApi {
	return {
		getIntegration: vi.fn(async () => detail()),
		listVersions: vi.fn(async () => ({ versions: [version(1, true), version(2)] })),
		getVersion: vi.fn(async (_id: string, number: number) => ({ ...version(number), source: '', canonical: '', graph: { flows: [], links: [] } }) as VersionDetail),
		deploy: vi.fn(async () => undefined),
		...overrides
	};
}

beforeEach(() => {
	vi.useFakeTimers();
	vi.setSystemTime(new Date('2026-12-05T12:00:00Z'));
});

afterEach(() => {
	vi.useRealTimers();
});

describe('the integration', () => {
	it('loads its detail and its versions, newest first', async () => {
		const store = new IntegrationStore('orders', api());
		await store.load();

		expect(store.detail?.id).toBe('orders');
		expect(store.versions.map((v) => v.number)).toEqual([2, 1]);
		expect(store.latest).toBe(2);
		expect(store.deployed).toBe(1);
		expect(store.loaded).toBe(true);
	});

	it('fetches its detail at most once a second, however often it is asked', async () => {
		const getIntegration = vi.fn(async () => detail());
		const store = new IntegrationStore('orders', api({ getIntegration }));

		await store.refreshDetail();
		await store.refreshDetail();
		await store.refreshDetail();
		expect(getIntegration).toHaveBeenCalledTimes(1);

		await vi.advanceTimersByTimeAsync(1000);
		expect(getIntegration).toHaveBeenCalledTimes(2);
		await vi.advanceTimersByTimeAsync(5000);
		expect(getIntegration).toHaveBeenCalledTimes(2);
	});

	it('says 404 when there is no integration of that id', async () => {
		const store = new IntegrationStore('nope', api({ getIntegration: vi.fn().mockRejectedValue(new ApiError({ status: 404, title: 'Integration not found' })) }));
		await store.refreshDetail();

		expect(store.problem).toMatchObject({ status: 404 });
	});

	it('fetches a version whole once, and keeps it', async () => {
		const getVersion = vi.fn(api().getVersion);
		const store = new IntegrationStore('orders', api({ getVersion }));

		expect(store.version(2)).toBeUndefined();
		await vi.advanceTimersByTimeAsync(0);
		expect(store.version(2)?.number).toBe(2);
		store.version(2);
		await vi.advanceTimersByTimeAsync(0);
		expect(getVersion).toHaveBeenCalledTimes(1);
	});

	it('deploys a version, then reads its versions and detail again', async () => {
		const listVersions = vi
			.fn<IntegrationApi['listVersions']>()
			.mockResolvedValueOnce({ versions: [version(2), version(1, true)] })
			.mockResolvedValue({ versions: [version(2, true), version(1)] });
		const deploy = vi.fn(async () => undefined);
		const store = new IntegrationStore('orders', api({ listVersions, deploy }));
		await store.load();

		const problem = await store.deploy(2);

		expect(problem).toBeUndefined();
		expect(deploy).toHaveBeenCalledWith('orders', { version: 2 });
		expect(store.deployed).toBe(2);
		expect(store.deploying).toBeUndefined();
	});

	it('answers the problem of a deploy that was refused', async () => {
		const store = new IntegrationStore('orders', api({ deploy: vi.fn().mockRejectedValue(new ApiError({ status: 422, title: 'Invalid' })) }));

		expect(await store.deploy(2)).toMatchObject({ status: 422, title: 'Invalid' });
	});
});

describe('the catalog', () => {
	it('fetches an entry once, and knows a step it does not have', async () => {
		const getCatalogEntry = vi.fn(async (name: string) => {
			if (name === 'nosuch') throw new ApiError({ status: 404, title: 'No such step' });
			return { name, steps: [] };
		});
		const catalog = new CatalogStore({ getCatalogEntry });

		expect(catalog.lookup('timer')).toEqual({ status: 'loading' });
		await vi.advanceTimersByTimeAsync(0);
		expect(catalog.lookup('timer')).toEqual({ status: 'found', entry: { name: 'timer', steps: [] } });
		catalog.lookup('timer');
		expect(getCatalogEntry).toHaveBeenCalledTimes(1);

		await catalog.load('nosuch');
		expect(catalog.lookup('nosuch')).toEqual({ status: 'missing' });
	});

	it('can ask again for an entry that failed', async () => {
		const getCatalogEntry = vi
			.fn()
			.mockRejectedValueOnce(new ApiError({ status: 503, title: 'The workbench cannot be reached' }))
			.mockResolvedValue({ name: 'log', steps: [] });
		const catalog = new CatalogStore({ getCatalogEntry });

		expect(await catalog.load('log')).toMatchObject({ status: 'failed', problem: { status: 503 } });
		expect(await catalog.load('log')).toMatchObject({ status: 'found' });
	});
});

describe('the notes', () => {
	it('lists, sets, replaces and deletes the note of a target', async () => {
		const putNote = vi.fn(async (_id: string, body: { target: object; markdown: string }) => ({
			target: body.target,
			markdown: body.markdown,
			author: 'human' as const,
			updatedAt: '2026-12-05T12:00:00Z'
		}));
		const deleteNote = vi.fn(async () => undefined);
		const notes = new NotesStore('orders', {
			listNotes: vi.fn(async () => ({ notes: [{ target: {}, markdown: 'The example', author: 'ai' as const, updatedAt: 'x' }] })),
			putNote,
			deleteNote
		});
		await notes.load();
		expect(notes.of({})?.markdown).toBe('The example');
		expect(notes.of({ flow: 'intake' })).toBeUndefined();

		await notes.put({ flow: 'intake', step: 'tick' }, 'Every second');
		await notes.put({ flow: 'intake', step: 'tick' }, 'Changed');
		expect(notes.of({ flow: 'intake', step: 'tick' })?.markdown).toBe('Changed');
		expect(notes.notes).toHaveLength(2);
		// Only the fields a target has go to the Factory.
		await notes.put({ step: 'tick' }, 'Only a step');
		expect(putNote.mock.calls.at(-1)?.[1].target).toEqual({});

		await notes.delete({ flow: 'intake', step: 'tick' });
		expect(deleteNote).toHaveBeenCalledWith('orders', { flow: 'intake', step: 'tick' });
		expect(notes.of({ flow: 'intake', step: 'tick' })).toBeUndefined();
	});
});
