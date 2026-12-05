// The mock is only worth developing against while its answers have the
// shapes of the contract. This test reads api/openapi.yaml and checks every
// answer of the mock against the schema the contract names for it.
//
// AIF_OPENAPI overrides the path of the contract (default ../api/openapi.yaml).

import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { parseDocument } from 'yaml';
import { readContract } from '../scripts/contract.mjs';
import { createMock } from './server.mjs';

type Schema = {
	$ref?: string;
	type?: string;
	enum?: unknown[];
	required?: string[];
	properties?: Record<string, Schema>;
	items?: Schema;
	allOf?: Schema[];
	pattern?: string;
	format?: string;
	minimum?: number;
	maximum?: number;
	minLength?: number;
	maxLength?: number;
};

type Contract = {
	paths: Record<string, Record<string, { responses: Record<string, unknown> }>>;
	components: { schemas: Record<string, Schema>; responses: Record<string, unknown> };
};

function loadContract(): Contract {
	const { file, text } = readContract();
	const document = parseDocument(text);
	if (document.errors.length > 0) {
		const first = document.errors[0]!;
		throw new Error(`The contract ${file} is not valid YAML: ${first.message}`);
	}
	return document.toJS() as Contract;
}

const contract = loadContract();

function resolve(schema: Schema): Schema {
	if (!schema.$ref) return schema;
	const name = schema.$ref.replace('#/components/schemas/', '');
	const target = contract.components.schemas[name];
	if (!target) throw new Error(`The contract has no schema ${name}`);
	return resolve(target);
}

/** The properties a schema allows, through $ref and allOf. */
function propertiesOf(schema: Schema): Record<string, Schema> {
	const own = resolve(schema);
	return Object.assign({}, ...(own.allOf ?? []).map(propertiesOf), own.properties ?? {});
}

/**
 * What is wrong with `value` as a `schema`: the subset of JSON Schema the
 * contract uses, and stricter in one way: a property the contract does not
 * have is an error, so that the mock cannot invent fields.
 */
function violations(value: unknown, schema: Schema, at = '$'): string[] {
	const s = resolve(schema);
	const found: string[] = [];
	for (const part of s.allOf ?? []) found.push(...violations(value, part, at));

	if (s.enum && !s.enum.includes(value)) found.push(`${at}: ${JSON.stringify(value)} is not one of ${s.enum.join(', ')}`);

	switch (s.type) {
		case 'string':
			if (typeof value !== 'string') return [...found, `${at}: not a string`];
			if (s.pattern && !new RegExp(s.pattern).test(value)) found.push(`${at}: does not match ${s.pattern}`);
			if (s.format === 'date-time' && !/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d+)?Z$/.test(value)) {
				found.push(`${at}: ${value} is not an RFC 3339 time in UTC`);
			}
			break;
		case 'integer':
			if (!Number.isInteger(value)) return [...found, `${at}: not an integer`];
			break;
		case 'number':
			if (typeof value !== 'number' || !Number.isFinite(value)) return [...found, `${at}: not a number`];
			break;
		case 'array':
			if (!Array.isArray(value)) return [...found, `${at}: not an array`];
			value.forEach((item, index) => found.push(...violations(item, s.items ?? {}, `${at}[${index}]`)));
			break;
		case 'object': {
			if (typeof value !== 'object' || value === null || Array.isArray(value)) return [...found, `${at}: not an object`];
			const record = value as Record<string, unknown>;
			for (const name of s.required ?? []) {
				if (!(name in record)) found.push(`${at}: ${name} is missing`);
			}
			for (const [name, property] of Object.entries(s.properties ?? {})) {
				if (name in record) found.push(...violations(record[name], property, `${at}.${name}`));
			}
			break;
		}
	}
	return found;
}

/** `violations`, and no property outside the contract at the top or one level down. */
function check(value: unknown, schemaName: string): string[] {
	const schema = { $ref: `#/components/schemas/${schemaName}` };
	return [...violations(value, schema), ...unknown(value, schema, '$')];
}

function unknown(value: unknown, schema: Schema, at: string): string[] {
	const s = resolve(schema);
	if (Array.isArray(value)) {
		return value.flatMap((item, index) => unknown(item, s.items ?? {}, `${at}[${index}]`));
	}
	if (typeof value !== 'object' || value === null) return [];
	const allowed = propertiesOf(schema);
	return Object.entries(value).flatMap(([name, inner]) =>
		name in allowed ? unknown(inner, allowed[name]!, `${at}.${name}`) : [`${at}.${name} is not in the contract`]
	);
}

// --- the mock, on a port of its own -----------------------------------------

let mock: ReturnType<typeof createMock>;
let base: string;

beforeAll(async () => {
	mock = createMock({ tickMs: 20, deltaMs: 60, transitionMs: 40 });
	base = (await mock.listen()).url;
});

afterAll(async () => {
	await mock.close();
});

async function call(method: string, route: string, body?: unknown) {
	const response = await fetch(base + route, {
		method,
		headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
		body: body === undefined ? undefined : JSON.stringify(body)
	});
	const type = response.headers.get('content-type') ?? '';
	return {
		status: response.status,
		type,
		cache: response.headers.get('cache-control'),
		body: type.includes('json') ? ((await response.json()) as unknown) : await response.text()
	};
}

/** Reads server-sent events until `enough` says so. */
async function events(enough: (seen: { event: string; data: unknown }[]) => boolean, withinMs = 4000) {
	const abort = new AbortController();
	const timer = setTimeout(() => abort.abort(), withinMs);
	const response = await fetch(`${base}/api/events`, { signal: abort.signal });
	const seen: { event: string; data: unknown }[] = [];
	const comments: string[] = [];
	let buffer = '';
	try {
		const decoder = new TextDecoder();
		for await (const chunk of response.body as unknown as AsyncIterable<Uint8Array>) {
			buffer += decoder.decode(chunk, { stream: true });
			let end: number;
			while ((end = buffer.indexOf('\n\n')) >= 0) {
				const block = buffer.slice(0, end);
				buffer = buffer.slice(end + 2);
				const lines = block.split('\n');
				comments.push(...lines.filter((line) => line.startsWith(':')));
				const event = lines.find((line) => line.startsWith('event: '))?.slice(7);
				const data = lines.find((line) => line.startsWith('data: '))?.slice(6);
				if (event && data) seen.push({ event, data: JSON.parse(data) });
			}
			if (enough(seen)) break;
		}
	} catch {
		// The time is up, or the server ended the stream: what was seen is the answer.
	} finally {
		clearTimeout(timer);
		abort.abort();
	}
	return { seen, comments, type: response.headers.get('content-type'), cache: response.headers.get('cache-control') };
}

describe('the contract', () => {
	it('is the one this test knows', () => {
		expect(Object.keys(contract.paths).sort()).toEqual([
			'/api/events',
			'/api/health',
			'/api/integrations',
			'/api/integrations/{id}',
			'/api/integrations/{id}/play',
			'/api/integrations/{id}/stats',
			'/api/integrations/{id}/stop'
		]);
	});
});

describe('the checker', () => {
	it('finds what is wrong', () => {
		const summary = {
			id: 'Orders',
			name: 'Orders',
			desiredState: 'paused',
			state: 'running',
			version: 1.5,
			replicas: { desired: 1 },
			counters: { processed: 0, failed: 0, inFlight: 0 },
			updatedAt: '2026-12-05 12:00',
			colour: 'green'
		};

		const found = check(summary, 'IntegrationSummary').join('\n');

		expect(found).toContain('$.id: does not match');
		expect(found).toContain('$.desiredState: "paused" is not one of');
		expect(found).toContain('$.version: not an integer');
		expect(found).toContain('$.replicas: ready is missing');
		expect(found).toContain('$.updatedAt');
		expect(found).toContain('$.colour is not in the contract');
	});
});

describe('the mock answers with the shapes of the contract', () => {
	it('GET /api/health', async () => {
		const answer = await call('GET', '/api/health');

		expect(answer.status).toBe(200);
		expect(answer.cache).toBe('no-store');
		expect(check(answer.body, 'Health')).toEqual([]);
	});

	it('GET /api/integrations, sorted by name', async () => {
		const answer = await call('GET', '/api/integrations');
		const { integrations } = answer.body as { integrations: { id: string; name: string; state: string }[] };

		expect(answer.status).toBe(200);
		expect(check(answer.body, 'IntegrationList')).toEqual([]);
		expect(integrations.map((item) => item.name)).toEqual(
			[...integrations.map((item) => item.name)].sort((a, b) => a.localeCompare(b, 'en'))
		);
		// Enough variety to develop against, and the one that ticks.
		expect(new Set(integrations.map((item) => item.state))).toEqual(new Set(['running', 'stopped', 'degraded', 'failed']));
		expect(integrations.map((item) => item.id)).toContain('ticker');
	});

	it('GET /api/integrations/{id}', async () => {
		for (const id of ['ticker', 'invoices', 'ledger-sync', 'edi-inbound']) {
			const answer = await call('GET', `/api/integrations/${id}`);

			expect(answer.status).toBe(200);
			expect(check(answer.body, 'IntegrationDetail'), id).toEqual([]);
		}
	});

	it('a Problem for an integration that is not there', async () => {
		for (const [method, route] of [
			['GET', '/api/integrations/nope'],
			['POST', '/api/integrations/nope/play'],
			['POST', '/api/integrations/nope/stop'],
			['GET', '/api/integrations/nope/stats']
		] as const) {
			const answer = await call(method, route);

			expect(answer.status, route).toBe(404);
			expect(answer.type).toBe('application/problem+json');
			expect(answer.cache).toBe('no-store');
			expect(check(answer.body, 'Problem'), route).toEqual([]);
		}
	});

	it('GET /api/integrations/{id}/stats: one bucket a minute, oldest first', async () => {
		const answer = await call('GET', '/api/integrations/orders/stats');
		const { buckets } = answer.body as { buckets: { start: string }[] };

		expect(answer.status).toBe(200);
		expect(check(answer.body, 'StatsSeries')).toEqual([]);
		expect(buckets).toHaveLength(60);
		const starts = buckets.map((bucket) => Date.parse(bucket.start));
		starts.forEach((start, index) => {
			expect(start % 60_000).toBe(0);
			if (index > 0) expect(start - starts[index - 1]!).toBe(60_000);
		});

		const short = await call('GET', '/api/integrations/orders/stats?minutes=5');
		expect((short.body as { buckets: unknown[] }).buckets).toHaveLength(5);
	});

	it('a Problem for minutes outside 1 to 1440', async () => {
		for (const minutes of ['0', '1441', 'x', '1.5']) {
			const answer = await call('GET', `/api/integrations/orders/stats?minutes=${minutes}`);

			expect(answer.status, minutes).toBe(400);
			expect(check(answer.body, 'Problem')).toEqual([]);
		}
	});

	it('POST /api/integrations: created stopped, then a conflict', async () => {
		const created = await call('POST', '/api/integrations', { name: 'New flow', source: 'flow {}' });

		expect(created.status).toBe(201);
		expect(check(created.body, 'IntegrationDetail')).toEqual([]);
		expect(created.body).toMatchObject({ id: 'new-flow', version: 1, state: 'stopped', desiredState: 'stopped' });

		const again = await call('POST', '/api/integrations', { id: 'new-flow', name: 'Again', source: '' });
		expect(again.status).toBe(409);
		expect(check(again.body, 'Problem')).toEqual([]);

		const invalid = await call('POST', '/api/integrations', { name: '', source: '' });
		expect(invalid.status).toBe(400);
		expect(check(invalid.body, 'Problem')).toEqual([]);
	});
});

describe('the mock behaves as the contract says', () => {
	it('Stop and Play answer 202 at once and the state follows', async () => {
		await call('POST', '/__mock/reset');

		const stop = await call('POST', '/api/integrations/ticker/stop');
		expect(stop.status).toBe(202);
		expect(check(stop.body, 'IntegrationSummary')).toEqual([]);
		expect(stop.body).toMatchObject({ desiredState: 'stopped', state: 'stopping', replicas: { desired: 0 } });

		await expect
			.poll(async () => (await call('GET', '/api/integrations/ticker')).body)
			.toMatchObject({ state: 'stopped', counters: { inFlight: 0 } });

		// Stop on a stopped integration changes nothing.
		const before = (await call('GET', '/api/integrations/ticker')).body as { updatedAt: string };
		const again = await call('POST', '/api/integrations/ticker/stop');
		expect(again.status).toBe(202);
		expect((again.body as { updatedAt: string }).updatedAt).toBe(before.updatedAt);

		const play = await call('POST', '/api/integrations/ticker/play');
		expect(play.status).toBe(202);
		expect(play.body).toMatchObject({ desiredState: 'running', state: 'starting', replicas: { desired: 1, ready: 0 } });

		await expect
			.poll(async () => (await call('GET', '/api/integrations/ticker')).body)
			.toMatchObject({ state: 'running', replicas: { desired: 1, ready: 1 } });
	});

	it('counts never go down, and stand still while stopped', async () => {
		await call('POST', '/__mock/reset');
		const processed = async () =>
			((await call('GET', '/api/integrations/orders')).body as { counters: { processed: number } }).counters.processed;

		const first = await processed();
		await expect.poll(processed).toBeGreaterThan(first);

		await call('POST', '/api/integrations/orders/stop');
		await expect.poll(async () => (await call('GET', '/api/integrations/orders')).body).toMatchObject({ state: 'stopped' });
		const stopped = await processed();
		await new Promise((resolve) => setTimeout(resolve, 150));
		expect(await processed()).toBe(stopped);
	});

	it('/api/events: a snapshot first, then deltas with whole summaries', async () => {
		await call('POST', '/__mock/reset');

		const stream = await events((seen) => seen.filter((event) => event.event === 'fleet.delta').length >= 2);

		expect(stream.type).toBe('text/event-stream');
		expect(stream.cache).toBe('no-store');
		expect(stream.seen[0]?.event).toBe('fleet.snapshot');
		expect(check(stream.seen[0]?.data, 'FleetSnapshot')).toEqual([]);
		expect((stream.seen[0]?.data as { integrations: unknown[] }).integrations).toHaveLength(6);
		const deltas = stream.seen.slice(1);
		expect(deltas.every((event) => event.event === 'fleet.delta')).toBe(true);
		for (const event of deltas) expect(check(event.data, 'FleetDelta')).toEqual([]);
	});

	it('/api/events: a ping when nothing else is sent', async () => {
		const quiet = createMock({ tickMs: 10_000, deltaMs: 10_000, pingMs: 50 });
		const previous = base;
		try {
			base = (await quiet.listen()).url;
			const stream = await events(() => false, 1300);

			expect(stream.seen.map((event) => event.event)).toEqual(['fleet.snapshot']);
			expect(stream.comments).toContain(': ping');
		} finally {
			base = previous;
			await quiet.close();
		}
	});

	it('a delta names what was added and what was removed', async () => {
		await call('POST', '/__mock/reset');
		const watching = events((seen) =>
			seen.some((event) => (event.data as { removed?: string[] }).removed?.includes('extra'))
		);
		await new Promise((resolve) => setTimeout(resolve, 100));

		await call('PUT', '/__mock/integrations/extra', { name: 'Extra' });
		await new Promise((resolve) => setTimeout(resolve, 150));
		await call('DELETE', '/__mock/integrations/extra');
		const { seen } = await watching;

		const added = seen.find((event) =>
			(event.data as { changed?: { id: string }[] }).changed?.some((summary) => summary.id === 'extra')
		);
		expect(added?.event).toBe('fleet.delta');
		for (const event of seen.slice(1)) expect(check(event.data, 'FleetDelta')).toEqual([]);
	});
});

describe('the hooks for tests', () => {
	it('force a state with its reason', async () => {
		await call('POST', '/__mock/reset');
		const reason = 'runtime exited: <b>boom</b>';

		await call('POST', '/__mock/integrations/ticker/state', { state: 'failed', reason });
		const answer = await call('GET', '/api/integrations/ticker');

		expect(check(answer.body, 'IntegrationDetail')).toEqual([]);
		expect(answer.body).toMatchObject({ state: 'failed', reason, desiredState: 'running', replicas: { ready: 0 } });
	});

	it('make the next Play or Stop fail with a Problem', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/fail-next', { status: 503, title: 'Runtime unavailable', detail: 'no dif' });

		const failed = await call('POST', '/api/integrations/ticker/stop');
		expect(failed.status).toBe(503);
		expect(failed.type).toBe('application/problem+json');
		expect(failed.body).toEqual({ title: 'Runtime unavailable', status: 503, detail: 'no dif' });

		expect((await call('POST', '/api/integrations/ticker/stop')).status).toBe(202);
	});

	it('drop the stream and bring it back', async () => {
		await call('POST', '/__mock/reset');
		const open = events(() => false, 3000);
		await new Promise((resolve) => setTimeout(resolve, 100));

		await call('POST', '/__mock/stream', { up: false });
		const ended = await open;
		expect(ended.seen[0]?.event).toBe('fleet.snapshot');

		const refused = await call('GET', '/api/events');
		expect(refused.status).toBe(503);
		expect(check(refused.body, 'Problem')).toEqual([]);

		await call('POST', '/__mock/stream', { up: true });
		const back = await events((seen) => seen.length >= 1);
		expect(back.seen[0]?.event).toBe('fleet.snapshot');
	});

	it('reset brings the seeded fleet back', async () => {
		await call('PUT', '/__mock/integrations/extra', { name: 'Extra' });
		await call('POST', '/api/integrations/ticker/stop');

		await call('POST', '/__mock/reset');
		const { integrations } = (await call('GET', '/api/integrations')).body as { integrations: { id: string; state: string }[] };

		expect(integrations.map((item) => item.id)).not.toContain('extra');
		expect(integrations.find((item) => item.id === 'ticker')?.state).toBe('running');
	});
});
