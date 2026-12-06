import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError, type Api } from '../api/client.ts';
import type { IntegrationDetail, VersionDetail, VersionSummary } from '../api/types.ts';
import { summaryOf } from '../testing.ts';
import { CatalogStore } from './catalog.svelte.ts';
import { IntegrationStore } from './integration.svelte.ts';
import { NotesStore } from './notes.svelte.ts';

type IntegrationApi = Pick<Api, 'getIntegration' | 'listVersions' | 'getVersion' | 'deploy'>;

const TRACING = { profile: 'all' as const, maxBytes: 536870912, retentionMs: 86400000, maxValueBytes: 262144, instances: [] };

function detail(changes: Partial<IntegrationDetail> = {}): IntegrationDetail {
	return { ...summaryOf('orders'), flows: [], instances: [], createdAt: '2026-12-01T00:00:00Z', grants: [], sandboxed: true, tracing: TRACING, ...changes };
}

function version(number: number, deployed = false): VersionSummary {
	return { number, createdAt: '2026-12-05T12:00:00Z', author: 'human', by: { id: 'local', name: 'local' }, flowCount: 4, sha256: 'x', deployed };
}

const OFF = { enabled: false, targetInFlight: 10, cooldownSeconds: 60 };

function api(overrides: Partial<IntegrationApi> = {}): IntegrationApi {
	return {
		getIntegration: vi.fn(async () => detail()),
		listVersions: vi.fn(async () => ({ versions: [version(1, true), version(2)] })),
		getVersion: vi.fn(
			async (_id: string, number: number): Promise<VersionDetail> => ({
				...version(number),
				source: '',
				canonical: '',
				graph: { flows: [], links: [] },
				capabilities: [],
				ungrantable: []
			})
		),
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

	it('tries the versions again after a failure, by itself and on retryFailed once the wait is over', async () => {
		const down = new ApiError({ status: 503, title: 'Service Unavailable' });
		const listVersions = vi.fn<IntegrationApi['listVersions']>().mockRejectedValueOnce(down).mockResolvedValue({ versions: [version(1, true)] });
		const store = new IntegrationStore('orders', api({ listVersions }), { retry: { first: 2000, longest: 2000 } });

		await store.loadVersions();
		expect(store.loaded).toBe(false);
		expect(store.versionsProblem).toMatchObject({ status: 503 });
		// The detail is not taken for a missing integration.
		expect(store.problem).toBeUndefined();

		store.retryFailed();
		await vi.advanceTimersByTimeAsync(0);
		expect(listVersions).toHaveBeenCalledTimes(1);

		await vi.advanceTimersByTimeAsync(2000);
		expect(listVersions).toHaveBeenCalledTimes(2);
		expect(store.loaded).toBe(true);
		expect(store.versionsProblem).toBeUndefined();
	});

	it('tries a version again after a failure, and at once on retry', async () => {
		const down = new ApiError({ status: 503, title: 'Service Unavailable' });
		const ok = api().getVersion;
		const getVersion = vi.fn<IntegrationApi['getVersion']>().mockRejectedValueOnce(down).mockRejectedValueOnce(down).mockImplementation(ok);
		const store = new IntegrationStore('orders', api({ getVersion }), { retry: { first: 5000, longest: 5000 } });

		store.version(1);
		await vi.advanceTimersByTimeAsync(0);
		expect(store.versionProblem(1)).toMatchObject({ status: 503 });
		// Before its wait is over, a read does not ask again.
		store.version(1);
		await vi.advanceTimersByTimeAsync(0);
		expect(getVersion).toHaveBeenCalledTimes(1);

		await vi.advanceTimersByTimeAsync(5000);
		expect(getVersion).toHaveBeenCalledTimes(2);

		await store.retry();
		expect(store.version(1)?.number).toBe(1);
		expect(store.versionProblem(1)).toBeUndefined();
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

describe('the bounds of scaling', () => {
	it('are set, and the detail is read again', async () => {
		const setScaling = vi.fn(async () => summaryOf('orders', { scaling: { class: 'scalable', minReplicas: 2, maxReplicas: 3, autoscale: OFF } }));
		const getIntegration = vi.fn(async () => detail({ scaling: { class: 'scalable', minReplicas: 2, maxReplicas: 3, autoscale: OFF } }));
		const store = new IntegrationStore('orders', { ...api({ getIntegration }), setScaling });

		const pending = store.setScaling(2, 3);
		expect(store.settingScaling).toBe(true);
		expect(await pending).toBeUndefined();

		expect(setScaling).toHaveBeenCalledWith('orders', { minReplicas: 2, maxReplicas: 3 });
		expect(getIntegration).toHaveBeenCalled();
		expect(store.detail?.scaling).toEqual({ class: 'scalable', minReplicas: 2, maxReplicas: 3, autoscale: OFF });
		expect(store.settingScaling).toBe(false);
	});

	it('take the answer at once, so that nothing shows the old bounds while the detail is read again', async () => {
		const answer = summaryOf('orders', { scaling: { class: 'scalable', minReplicas: 2, maxReplicas: 4, autoscale: OFF }, updatedAt: '2026-12-05T12:00:05Z' });
		let reads = 0;
		const getIntegration = vi.fn(async () => {
			reads += 1;
			if (reads > 1) throw new ApiError({ title: 'Service Unavailable', status: 503 });
			return detail();
		});
		const store = new IntegrationStore('orders', { ...api({ getIntegration }), setScaling: vi.fn(async () => answer) });
		await store.refreshDetail();

		expect(await store.setScaling(2, 4)).toBeUndefined();
		expect(store.detail?.scaling).toEqual({ class: 'scalable', minReplicas: 2, maxReplicas: 4, autoscale: OFF });
		expect(store.detail?.updatedAt).toBe('2026-12-05T12:00:05Z');
		expect(store.detail?.flows).toEqual([]);
	});

	it('answer a refusal with its code and detail, for the field it belongs to', async () => {
		const refusal = new ApiError({ title: 'Conflict', status: 409, code: 'singleton', detail: 'ticker runs one instance only.' });
		const store = new IntegrationStore('orders', { ...api(), setScaling: vi.fn(async () => Promise.reject(refusal)) });

		expect(await store.setScaling(1, 3)).toEqual({ title: 'Conflict', status: 409, code: 'singleton', detail: 'ticker runs one instance only.' });
		expect(store.settingScaling).toBe(false);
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

	it('asks again for an entry that failed: by itself after a wait, on a lookup after it, and at once on retry', async () => {
		const down = new ApiError({ status: 503, title: 'Service Unavailable', code: 'workbench-unavailable' });
		const getCatalogEntry = vi.fn().mockRejectedValueOnce(down).mockRejectedValueOnce(down).mockResolvedValue({ name: 'log', steps: [] });
		const catalog = new CatalogStore({ getCatalogEntry });

		expect(await catalog.load('log')).toMatchObject({ status: 'failed', problem: { status: 503 } });
		// Not at once again.
		expect(catalog.lookup('log')).toMatchObject({ status: 'failed' });
		await vi.advanceTimersByTimeAsync(0);
		expect(getCatalogEntry).toHaveBeenCalledTimes(1);

		// By itself after the wait.
		await vi.advanceTimersByTimeAsync(1000);
		expect(getCatalogEntry).toHaveBeenCalledTimes(2);
		expect(catalog.lookup('log')).toMatchObject({ status: 'failed' });

		// At once on retry.
		expect(await catalog.retry('log')).toMatchObject({ status: 'found' });
		expect(catalog.lookup('log')).toMatchObject({ status: 'found' });
	});
});

describe('the notes', () => {
	it('lists, sets, replaces and deletes the note of a target', async () => {
		const putNote = vi.fn(async (_id: string, body: { target: object; markdown: string }) => ({
			target: body.target,
			markdown: body.markdown,
			author: 'human' as const,
			by: 'local',
			updatedAt: '2026-12-05T12:00:00Z'
		}));
		const deleteNote = vi.fn(async () => undefined);
		const notes = new NotesStore('orders', {
			listNotes: vi.fn(async () => ({ notes: [{ target: {}, markdown: 'The example', author: 'ai' as const, by: 'local', updatedAt: 'x' }] })),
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
