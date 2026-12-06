import { describe, expect, it, vi } from 'vitest';
import { ApiError, createApi } from './client.ts';

function answering(status: number, body: unknown, contentType = 'application/json') {
	return vi.fn(async (_input: string, _init?: RequestInit) => {
		const text = typeof body === 'string' ? body : JSON.stringify(body);
		return new Response(text, { status, headers: { 'Content-Type': contentType } });
	});
}

async function problemOf(call: Promise<unknown>) {
	const error = await call.then(
		() => undefined,
		(reason: unknown) => reason
	);
	expect(error).toBeInstanceOf(ApiError);
	return (error as ApiError).problem;
}

describe('the client', () => {
	it('posts Play and Stop to the path of the integration', async () => {
		const fetch = answering(202, { id: 'orders' });
		const api = createApi(fetch);

		await api.play('orders');
		await api.stop('orders');

		expect(fetch.mock.calls.map(([url, init]) => [init?.method, url])).toEqual([
			['POST', '/api/integrations/orders/play'],
			['POST', '/api/integrations/orders/stop']
		]);
	});

	it('posts a scale and puts the bounds, with their bodies', async () => {
		const fetch = answering(202, { id: 'orders' });
		const api = createApi(fetch);

		await api.scale('orders', { replicas: 3 });
		await api.setScaling('orders', { minReplicas: 1, maxReplicas: 4 });

		expect(fetch.mock.calls.map(([url, init]) => [init?.method, url, init?.body])).toEqual([
			['POST', '/api/integrations/orders/scale', '{"replicas":3}'],
			['PUT', '/api/integrations/orders/scaling', '{"minReplicas":1,"maxReplicas":4}']
		]);
	});

	it('throws a refused scale with its code and detail', async () => {
		const api = createApi(
			answering(
				409,
				{ title: 'Conflict', status: 409, code: 'singleton', detail: 'ticker runs one instance only: flow main, source tick (timer).' },
				'application/problem+json'
			)
		);

		const problem = await problemOf(api.scale('ticker', { replicas: 2 }));

		expect(problem).toMatchObject({ status: 409, code: 'singleton', detail: expect.stringContaining('source tick') });
	});

	it('takes an accepted scale whose body cannot be read as accepted', async () => {
		const api = createApi(answering(202, 'not json', 'text/plain'));
		await expect(api.scale('orders', { replicas: 2 })).resolves.toBeUndefined();
	});

	it('asks for stats with the minutes as a query', async () => {
		const fetch = answering(200, { bucketSeconds: 60, buckets: [] });
		const api = createApi(fetch);

		await api.stats('orders', { minutes: 60 });
		await api.stats('orders');

		expect(fetch.mock.calls.map(([url]) => url)).toEqual([
			'/api/integrations/orders/stats?minutes=60',
			'/api/integrations/orders/stats'
		]);
	});

	it('escapes what goes into a path', async () => {
		const fetch = answering(200, {});
		await createApi(fetch).getIntegration('a/b?c');

		expect(fetch.mock.calls[0]?.[0]).toBe('/api/integrations/a%2Fb%3Fc');
	});

	it('answers the body of a good answer', async () => {
		const api = createApi(answering(200, { status: 'ok', version: '0.1.0' }));

		expect(await api.health()).toEqual({ status: 'ok', version: '0.1.0' });
	});

	it('throws the Problem of an error answer', async () => {
		const api = createApi(
			answering(
				404,
				{ title: 'Integration not found', status: 404, detail: 'There is no integration "x".' },
				'application/problem+json'
			)
		);

		expect(await problemOf(api.play('x'))).toEqual({
			title: 'Integration not found',
			status: 404,
			detail: 'There is no integration "x".'
		});
	});

	it('makes a Problem of an error answer that is not one', async () => {
		const api = createApi(answering(502, '<html>Bad Gateway</html>', 'text/html'));

		expect(await problemOf(api.stop('x'))).toMatchObject({
			title: 'The Factory did not answer as expected',
			status: 502
		});
	});

	it('makes a Problem of a request that never arrived', async () => {
		const api = createApi(async () => {
			throw new TypeError('Failed to fetch');
		});

		expect(await problemOf(api.play('x'))).toEqual({
			title: 'The Factory cannot be reached',
			status: 0,
			detail: 'Failed to fetch'
		});
	});

	it('makes a Problem of a command that gets no answer in time', async () => {
		// A Factory that never answers: only the signal ends the wait.
		const api = createApi(
			(_input, init) =>
				new Promise((_resolve, reject) => {
					init?.signal?.addEventListener('abort', () => reject(init.signal?.reason));
				}),
			{ commandTimeout: 30 }
		);

		expect(await problemOf(api.stop('x'))).toMatchObject({
			title: 'The Factory did not answer in time',
			status: 0
		});
	});

	it('takes an accepted command whose body is empty or not JSON as accepted', async () => {
		expect(await createApi(answering(202, '')).play('x')).toBeUndefined();
		expect(await createApi(answering(202, 'Accepted', 'text/plain')).stop('x')).toBeUndefined();
	});

	it('lets an aborted request stay an abort', async () => {
		const abort = new DOMException('The operation was aborted.', 'AbortError');
		const api = createApi(async () => {
			throw abort;
		});

		await expect(api.stats('x')).rejects.toBe(abort);
	});
});

describe('the client of slice 2', () => {
	it('sends each call of the design view to its path, with its method and JSON body', async () => {
		const fetch = answering(200, {});
		const api = createApi(fetch);

		await api.listVersions('orders');
		await api.getVersion('orders', 2);
		await api.putDraft('orders', { source: 'flow a {}' });
		await api.editDraft('orders', { edits: [{ op: 'removeOption', flow: 'f', step: 's', option: 'o' }], baseVersion: 1 });
		await api.saveDraft('orders', { message: 'Slower' });
		await api.deploy('orders', { version: 2 });
		await api.diff('orders', { from: '1', to: 'draft' });
		await api.putNote('orders', { target: { flow: 'intake' }, markdown: 'Note' });
		await api.listCatalog();
		await api.getCatalogEntry('timer');

		expect(fetch.mock.calls.map(([url, init]) => [init?.method, url, init?.body ?? null])).toEqual([
			['GET', '/api/integrations/orders/versions', null],
			['GET', '/api/integrations/orders/versions/2', null],
			['PUT', '/api/integrations/orders/draft', '{"source":"flow a {}"}'],
			['POST', '/api/integrations/orders/draft/edits', '{"edits":[{"op":"removeOption","flow":"f","step":"s","option":"o"}],"baseVersion":1}'],
			['POST', '/api/integrations/orders/draft/save', '{"message":"Slower"}'],
			['POST', '/api/integrations/orders/deploy', '{"version":2}'],
			['GET', '/api/integrations/orders/diff?from=1&to=draft', null],
			['PUT', '/api/integrations/orders/notes', '{"target":{"flow":"intake"},"markdown":"Note"}'],
			['GET', '/api/catalog', null],
			['GET', '/api/catalog/timer', null]
		]);
		expect(new Headers(fetch.mock.calls[2]?.[1]?.headers).get('Content-Type')).toBe('application/json');
	});

	it('deletes the draft and a note, the target of the note in the query', async () => {
		const fetch = vi.fn(async (_input: string, _init?: RequestInit) => new Response(null, { status: 204 }));
		const api = createApi(fetch);

		await api.discardDraft('orders');
		await api.deleteNote('orders', { flow: 'intake', step: 'tick' });

		expect(fetch.mock.calls.map(([url, init]) => [init?.method, url])).toEqual([
			['DELETE', '/api/integrations/orders/draft'],
			['DELETE', '/api/integrations/orders/notes?flow=intake&step=tick']
		]);
	});

	it('answers no draft for a 404 with code no-draft; another 404 is a missing integration', async () => {
		const none = createApi(answering(404, { title: 'No draft', status: 404, code: 'no-draft' }, 'application/problem+json'));
		expect(await none.getDraft('orders')).toBeUndefined();
		const gone = createApi(answering(404, { title: 'Integration not found', status: 404 }, 'application/problem+json'));
		expect(await problemOf(gone.getDraft('orders'))).toMatchObject({ status: 404, title: 'Integration not found' });
		const down = createApi(answering(503, { title: 'Down', status: 503, code: 'workbench-unavailable' }, 'application/problem+json'));
		expect(await problemOf(down.getDraft('orders'))).toMatchObject({ status: 503, code: 'workbench-unavailable' });
		const slow = createApi(answering(503, { title: 'Slow', status: 503, detail: 'took too long', code: 'workbench-timeout' }, 'application/problem+json'));
		expect(await problemOf(slow.getDraft('orders'))).toMatchObject({ status: 503, detail: 'took too long', code: 'workbench-timeout' });
	});

	it('refuses a document over 512 KiB before it is sent', async () => {
		const fetch = answering(200, {});
		const problem = await problemOf(createApi(fetch).putDraft('orders', { source: 'x'.repeat(512 * 1024 + 1) }));

		expect(problem).toMatchObject({ status: 413, title: 'The document is too large', detail: 'It is 513 KiB; a document is at most 512 KiB.' });
		expect(fetch).not.toHaveBeenCalled();
		await createApi(fetch).putDraft('orders', { source: 'é'.repeat(256 * 1024) });
		expect(fetch).toHaveBeenCalledTimes(1);
	});

	it('keeps the diagnostics of a 422', async () => {
		const body = { title: 'Invalid', status: 422, diagnostics: [{ severity: 'error', code: 'syntax-error', message: 'm' }] };
		const problem = await problemOf(createApi(answering(422, body, 'application/problem+json')).saveDraft('orders', {}));

		expect(problem.diagnostics).toHaveLength(1);
	});
});
