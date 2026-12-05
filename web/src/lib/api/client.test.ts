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
