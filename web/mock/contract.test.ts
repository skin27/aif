// The mock is only worth developing against while its answers have the
// shapes of the contract. This test reads api/openapi.yaml and checks every
// answer of the mock against the schema the contract names for it.
//
// AIF_OPENAPI overrides the path of the contract (default ../api/openapi.yaml).

import { afterAll, beforeAll, describe, expect, it } from 'vitest';
import { parseDocument } from 'yaml';
import { readContract } from '../scripts/contract.mjs';
import { SseDecoder } from '../src/lib/assistant/sse.ts';
import { createMock } from './server.mjs';

type Schema = {
	$ref?: string;
	type?: string;
	enum?: unknown[];
	required?: string[];
	properties?: Record<string, Schema>;
	items?: Schema;
	allOf?: Schema[];
	oneOf?: Schema[];
	additionalProperties?: Schema | boolean;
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

	if (s.oneOf) {
		const matching = s.oneOf.filter((option) => violations(value, option, at).length === 0).length;
		if (matching !== 1) found.push(`${at}: matches ${matching} of the oneOf schemas, not one`);
	}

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
		case 'boolean':
			if (typeof value !== 'boolean') return [...found, `${at}: not a boolean`];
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
			if (typeof s.additionalProperties === 'object') {
				for (const [name, inner] of Object.entries(record)) {
					if (!(name in (s.properties ?? {}))) found.push(...violations(inner, s.additionalProperties, `${at}.${name}`));
				}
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
	// A schema that says nothing of its shape (TraceMessage.body: any value) allows anything inside.
	if (!s.type && !s.properties && !s.items && !s.allOf && !s.oneOf && s.additionalProperties === undefined) return [];
	if (Array.isArray(value)) {
		return value.flatMap((item, index) => unknown(item, s.items ?? {}, `${at}[${index}]`));
	}
	if (typeof value !== 'object' || value === null) return [];
	const allowed = propertiesOf(schema);
	const extra = s.additionalProperties;
	// `additionalProperties: true` (MCP's messages): anything goes inside.
	if (extra === true) return [];
	return Object.entries(value).flatMap(([name, inner]) =>
		name in allowed
			? unknown(inner, allowed[name]!, `${at}.${name}`)
			: typeof extra === 'object'
				? unknown(inner, extra, `${at}.${name}`)
				: [`${at}.${name} is not in the contract`]
	);
}

// --- the mock, on a port of its own -----------------------------------------

let mock: ReturnType<typeof createMock>;
let base: string;

beforeAll(async () => {
	mock = createMock({ tickMs: 20, deltaMs: 60, transitionMs: 40, rolloutStepMs: 60, turnDelayMs: 1, autoscaleMs: 120, sentinelRunMs: 60 });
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
			'/api/assistant',
			'/api/catalog',
			'/api/catalog/{name}',
			'/api/changes',
			'/api/changes/{changeId}',
			'/api/changes/{changeId}/approve',
			'/api/changes/{changeId}/reject',
			'/api/chat/sessions',
			'/api/chat/sessions/{sessionId}',
			'/api/chat/sessions/{sessionId}/messages',
			'/api/chat/sessions/{sessionId}/shares',
			'/api/events',
			'/api/health',
			'/api/integrations',
			'/api/integrations/{id}',
			'/api/integrations/{id}/deploy',
			'/api/integrations/{id}/diff',
			'/api/integrations/{id}/draft',
			'/api/integrations/{id}/draft/edits',
			'/api/integrations/{id}/draft/save',
			'/api/integrations/{id}/notes',
			'/api/integrations/{id}/play',
			'/api/integrations/{id}/sandbox-runs',
			'/api/integrations/{id}/scale',
			'/api/integrations/{id}/scaling',
			'/api/integrations/{id}/stats',
			'/api/integrations/{id}/stop',
			'/api/integrations/{id}/trace-events',
			'/api/integrations/{id}/traces',
			'/api/integrations/{id}/traces/{traceId}',
			'/api/integrations/{id}/traces/{traceId}/replay',
			'/api/integrations/{id}/traces/{traceId}/states/{stateId}',
			'/api/integrations/{id}/tracing',
			'/api/integrations/{id}/versions',
			'/api/integrations/{id}/versions/{version}',
			'/api/sentinel',
			'/api/sentinel/run',
			'/api/session',
			'/api/tokens',
			'/api/tokens/{tokenId}',
			'/auth/callback',
			'/auth/login',
			'/auth/logout',
			'/mcp'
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

	it('POST /api/integrations: 422 with diagnostics for a document without a flow', async () => {
		const refused = await call('POST', '/api/integrations', { name: 'Empty', source: 'nothing here' });

		expect(refused.status).toBe(422);
		expect(check(refused.body, 'Problem')).toEqual([]);
		expect(refused.body).toMatchObject({ code: 'invalid-document' });
		expect((refused.body as { diagnostics: unknown[] }).diagnostics).toHaveLength(1);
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

	it('/api/events: an event ping every pingMs, with the time', async () => {
		const quiet = createMock({ tickMs: 10_000, deltaMs: 10_000, pingMs: 50 });
		const previous = base;
		try {
			base = (await quiet.listen()).url;
			const stream = await events(() => false, 1300);

			expect(stream.seen[0]?.event).toBe('fleet.snapshot');
			const pings = stream.seen.filter((event) => event.event === 'ping');
			expect(pings.length).toBeGreaterThan(0);
			for (const ping of pings) expect(check(ping.data, 'Ping')).toEqual([]);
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

// --- slice 2 ------------------------------------------------------------------

type Draft = {
	baseVersion: number;
	source: string;
	validation: { valid: boolean; diagnostics: { code: string; flow?: string; step?: string; option?: string; line?: number }[] };
	graph?: { flows: { id: string; steps: { id: string; options: Record<string, unknown> }[] }[] };
	changes?: { steps: { flow: string; step: string; change: string; options?: string[] }[] };
};

describe('slice 2: the mock answers with the shapes of the contract', () => {
	it('GET versions and one version, newest first, with the recorded graph of orders', async () => {
		await call('POST', '/__mock/reset');

		const list = await call('GET', '/api/integrations/orders/versions');
		expect(list.status).toBe(200);
		expect(check(list.body, 'VersionList')).toEqual([]);
		expect((list.body as { versions: { number: number; deployed: boolean }[] }).versions).toMatchObject([{ number: 1, deployed: true }]);

		const one = await call('GET', '/api/integrations/orders/versions/1');
		expect(one.status).toBe(200);
		expect(check(one.body, 'VersionDetail')).toEqual([]);
		const graph = (one.body as { graph: { flows: { id: string }[]; links: unknown[] } }).graph;
		expect(graph.flows.map((flow) => flow.id)).toEqual(['intake', 'review', 'fulfil', 'price']);
		expect(graph.links).toHaveLength(4);

		// The other integrations have versions 1 to their version, one flow each.
		const ledger = await call('GET', '/api/integrations/ledger-sync/versions');
		const versions = (ledger.body as { versions: { number: number; deployed: boolean }[] }).versions;
		expect(versions).toHaveLength(12);
		expect(versions[0]).toMatchObject({ number: 12, deployed: true });
		for (const id of ['ticker', 'invoices', 'edi-inbound', 'pricing']) {
			const latest = await call('GET', `/api/integrations/${id}/versions/1`);
			expect(check(latest.body, 'VersionDetail'), id).toEqual([]);
		}

		expect((await call('GET', '/api/integrations/orders/versions/9')).status).toBe(404);
	});

	it('the summary and the detail carry latestVersion, hasDraft and entry flows', async () => {
		await call('POST', '/__mock/reset');
		const detail = await call('GET', '/api/integrations/orders');

		expect(check(detail.body, 'IntegrationDetail')).toEqual([]);
		expect(detail.body).toMatchObject({ version: 1, latestVersion: 1, hasDraft: false });
		const flows = (detail.body as { flows: { id: string; entry: boolean }[] }).flows;
		expect(flows.map((flow) => [flow.id, flow.entry])).toEqual([
			['fulfil', false],
			['intake', true],
			['price', false],
			['review', false]
		]);
	});

	it('GET stats?flow= answers the buckets of a flow, and zero buckets for one never reported', async () => {
		const flow = await call('GET', '/api/integrations/orders/stats?flow=review&minutes=5');
		expect(check(flow.body, 'StatsSeries')).toEqual([]);
		expect((flow.body as { buckets: unknown[] }).buckets).toHaveLength(5);

		const none = await call('GET', '/api/integrations/orders/stats?flow=nope&minutes=3');
		expect(none.status).toBe(200);
		expect((none.body as { buckets: { processed: number }[] }).buckets.every((bucket) => bucket.processed === 0)).toBe(true);
	});

	it('no draft is a 404; an edit makes one from the latest version and marks the change', async () => {
		await call('POST', '/__mock/reset');
		const none = await call('GET', '/api/integrations/orders/draft');
		expect(none.status).toBe(404);
		expect(check(none.body, 'Problem')).toEqual([]);
		expect(none.body).toMatchObject({ code: 'no-draft' });
		// A missing integration is a 404 without that code.
		const gone = await call('GET', '/api/integrations/nope/draft');
		expect(gone.status).toBe(404);
		expect((gone.body as { code?: string }).code).toBeUndefined();

		const edited = await call('POST', '/api/integrations/orders/draft/edits', {
			edits: [{ op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value: 2500 }]
		});
		expect(edited.status).toBe(200);
		expect(check(edited.body, 'Draft')).toEqual([]);
		const draft = edited.body as Draft;
		expect(draft.baseVersion).toBe(1);
		expect(draft.validation.valid).toBe(true);
		expect(draft.source).toContain('timer:orders(period: 2500) as tick');
		expect(draft.changes?.steps).toEqual([{ flow: 'intake', step: 'tick', change: 'changed', options: ['period'] }]);

		const again = await call('GET', '/api/integrations/orders/draft');
		expect(check(again.body, 'Draft')).toEqual([]);
		expect((await call('GET', '/api/integrations/orders')).body).toMatchObject({ hasDraft: true });
	});

	it('an option the catalog does not list is a diagnostic unknown-option on that step and option', async () => {
		await call('POST', '/__mock/reset');
		const edited = await call('POST', '/api/integrations/orders/draft/edits', {
			edits: [{ op: 'setOption', flow: 'fulfil', step: 'done', option: 'level', value: 'loud' }]
		});
		const draft = edited.body as Draft;

		expect(check(edited.body, 'Draft')).toEqual([]);
		expect(draft.validation.valid).toBe(false);
		expect(draft.validation.diagnostics).toMatchObject([
			{ code: 'unknown-option', flow: 'fulfil', step: 'done', option: 'level', severity: 'error' }
		]);
		expect(draft.validation.diagnostics[0]?.line).toBeGreaterThan(0);

		// Saving an invalid draft: 422 with the diagnostics.
		const save = await call('POST', '/api/integrations/orders/draft/save', {});
		expect(save.status).toBe(422);
		expect(check(save.body, 'Problem')).toEqual([]);
		expect(save.body).toMatchObject({ code: 'invalid-document' });
		expect((save.body as { diagnostics: unknown[] }).diagnostics).toHaveLength(1);
	});

	it('an edit of a step the draft does not have is 422 and changes nothing; a bad edit is 400', async () => {
		await call('POST', '/__mock/reset');
		const unknown = await call('POST', '/api/integrations/orders/draft/edits', {
			edits: [{ op: 'removeOption', flow: 'intake', step: 'nope', option: 'x' }]
		});
		expect(unknown.status).toBe(422);
		expect(check(unknown.body, 'Problem')).toEqual([]);
		expect((await call('GET', '/api/integrations/orders/draft')).status).toBe(404);

		const bad = await call('POST', '/api/integrations/orders/draft/edits', { edits: [] });
		expect(bad.status).toBe(400);
	});

	it('PUT draft reads the options of the source; a source that does not parse is kept as an invalid draft', async () => {
		await call('POST', '/__mock/reset');
		const v1 = (await call('GET', '/api/integrations/orders/versions/1')).body as { canonical: string };
		const source = v1.canonical.replace('queue:review as next', 'queue:review(nosuch: 1) as next');

		const put = await call('PUT', '/api/integrations/orders/draft', { source });
		expect(put.status).toBe(200);
		expect(check(put.body, 'Draft')).toEqual([]);
		const draft = put.body as Draft;
		expect(draft.source).toBe(source);
		expect(draft.validation.diagnostics).toMatchObject([{ code: 'unknown-option', flow: 'review', step: 'next', option: 'nosuch' }]);

		const broken = await call('PUT', '/api/integrations/orders/draft', { source: `${source}\n{` });
		expect(check(broken.body, 'Draft')).toEqual([]);
		expect((broken.body as Draft).graph).toBeUndefined();
		expect((broken.body as Draft).validation.valid).toBe(false);

		// No structure to edit: 409.
		const edit = await call('POST', '/api/integrations/orders/draft/edits', {
			edits: [{ op: 'removeOption', flow: 'intake', step: 'tick', option: 'period' }]
		});
		expect(edit.status).toBe(409);
	});

	it('save makes the next version and discards the draft; a diff shows the changed line; deploy changes the version', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/api/integrations/orders/draft/edits', {
			edits: [{ op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value: 2500 }]
		});

		const draftDiff = await call('GET', '/api/integrations/orders/diff?from=1&to=draft');
		expect(check(draftDiff.body, 'Diff')).toEqual([]);

		const saved = await call('POST', '/api/integrations/orders/draft/save', { message: 'Slower' });
		expect(saved.status).toBe(201);
		expect(check(saved.body, 'VersionDetail')).toEqual([]);
		expect(saved.body).toMatchObject({ number: 2, message: 'Slower', deployed: false });
		expect((await call('GET', '/api/integrations/orders/draft')).status).toBe(404);
		expect((await call('GET', '/api/integrations/orders')).body).toMatchObject({ version: 1, latestVersion: 2, hasDraft: false });

		const diff = await call('GET', '/api/integrations/orders/diff?from=1&to=2');
		expect(diff.status).toBe(200);
		expect(check(diff.body, 'Diff')).toEqual([]);
		const lines = (diff.body as { lines: { op: string; text: string }[]; added: number; removed: number }).lines;
		expect(lines.filter((line) => line.op !== 'equal')).toEqual([
			{ op: 'remove', text: '  timer:orders(period: 1000) as tick', oldLine: 2 },
			{ op: 'add', text: '  timer:orders(period: 2500) as tick', newLine: 2 }
		]);
		expect(diff.body).toMatchObject({ added: 1, removed: 1 });

		const deployed = await call('POST', '/api/integrations/orders/deploy', { version: 2 });
		expect(deployed.status).toBe(202);
		expect(check(deployed.body, 'IntegrationSummary')).toEqual([]);
		expect(deployed.body).toMatchObject({ version: 2, latestVersion: 2 });
		const list = (await call('GET', '/api/integrations/orders/versions')).body as { versions: { number: number; deployed: boolean }[] };
		expect(list.versions.map((version) => [version.number, version.deployed])).toEqual([
			[2, true],
			[1, false]
		]);

		expect((await call('POST', '/api/integrations/orders/deploy', { version: 9 })).status).toBe(404);
		expect((await call('POST', '/api/integrations/orders/deploy', { version: 'x' })).status).toBe(400);
		expect((await call('GET', '/api/integrations/orders/diff?from=1&to=draft')).status).toBe(404);
		expect((await call('GET', '/api/integrations/orders/diff?from=x&to=1')).status).toBe(400);
	});

	it('save answers 409 for a stale base and for a draft that does not differ', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/api/integrations/orders/draft/edits', {
			edits: [{ op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value: 1000 }]
		});
		const unchanged = await call('POST', '/api/integrations/orders/draft/save', {});
		expect(unchanged.status).toBe(409);
		expect(check(unchanged.body, 'Problem')).toEqual([]);
		expect(unchanged.body).toMatchObject({ code: 'no-change' });

		await call('POST', '/api/integrations/orders/draft/edits', {
			edits: [{ op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value: 3000 }]
		});
		await call('POST', '/__mock/integrations/orders/version', { message: 'Elsewhere' });
		const stale = await call('POST', '/api/integrations/orders/draft/save', {});
		expect(stale.status).toBe(409);
		expect(stale.body).toMatchObject({ code: 'stale-base' });
		expect(check(stale.body, 'Problem')).toEqual([]);
	});

	it('DELETE draft discards it, and again changes nothing', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/api/integrations/orders/draft/edits', {
			edits: [{ op: 'removeOption', flow: 'intake', step: 'tick', option: 'period' }]
		});
		expect((await call('DELETE', '/api/integrations/orders/draft')).status).toBe(204);
		expect((await call('DELETE', '/api/integrations/orders/draft')).status).toBe(204);
		expect((await call('GET', '/api/integrations/orders/draft')).status).toBe(404);
	});

	it('notes: put, list, replace, delete; a step needs a flow', async () => {
		await call('POST', '/__mock/reset');
		const put = await call('PUT', '/api/integrations/orders/notes', { target: { flow: 'intake', step: 'tick' }, markdown: 'Every **second**' });
		expect(put.status).toBe(200);
		expect(check(put.body, 'Note')).toEqual([]);
		expect(put.body).toMatchObject({ target: { flow: 'intake', step: 'tick' }, author: 'human' });
		await call('PUT', '/api/integrations/orders/notes', { target: {}, markdown: 'The example' });
		await call('PUT', '/api/integrations/orders/notes', { target: { flow: 'intake', step: 'tick' }, markdown: 'Changed' });

		const list = await call('GET', '/api/integrations/orders/notes');
		expect(check(list.body, 'NoteList')).toEqual([]);
		expect((list.body as { notes: { markdown: string }[] }).notes.map((note) => note.markdown)).toEqual(['The example', 'Changed']);

		expect((await call('DELETE', '/api/integrations/orders/notes?flow=intake&step=tick')).status).toBe(204);
		expect(((await call('GET', '/api/integrations/orders/notes')).body as { notes: unknown[] }).notes).toHaveLength(1);

		expect((await call('PUT', '/api/integrations/orders/notes', { target: { step: 'tick' }, markdown: 'x' })).status).toBe(400);
		expect((await call('PUT', '/api/integrations/orders/notes', { target: {}, markdown: '' })).status).toBe(400);
		expect((await call('DELETE', '/api/integrations/orders/notes?step=tick')).status).toBe(400);
	});

	it('an option written as a list is kept as a list through edits of other options, and is valid', async () => {
		await call('POST', '/__mock/reset');
		const version = await call('GET', '/api/integrations/pricing/versions/2');
		expect(check(version.body, 'VersionDetail')).toEqual([]);
		const step = (version.body as Draft & { graph: NonNullable<Draft['graph']> }).graph.flows[0]?.steps.find((s) => s.id === 'currencies');
		expect(step?.options).toEqual({ name: 'currencies', value: ['EUR', 'USD'] });

		const edited = await call('POST', '/api/integrations/pricing/draft/edits', {
			edits: [{ op: 'setOption', flow: 'main', step: 'currencies', option: 'name', value: 'rates' }]
		});
		expect(check(edited.body, 'Draft')).toEqual([]);
		const draft = edited.body as Draft;
		expect(draft.validation.valid).toBe(true);
		expect(draft.graph?.flows[0]?.steps.find((s) => s.id === 'currencies')?.options).toEqual({ name: 'rates', value: ['EUR', 'USD'] });
		expect(draft.source).toContain('setheader(name: "rates", value: ["EUR","USD"]) as currencies');
		expect(draft.changes?.steps).toEqual([{ flow: 'main', step: 'currencies', change: 'changed', options: ['name'] }]);

		// The source as text keeps it too.
		const put = await call('PUT', '/api/integrations/pricing/draft', { source: draft.source.replace('["EUR","USD"]', '["EUR", "GBP"]') });
		expect((put.body as Draft).graph?.flows[0]?.steps.find((s) => s.id === 'currencies')?.options.value).toEqual(['EUR', 'GBP']);
	});

	it('a document over 512 KiB is refused with 413', async () => {
		await call('POST', '/__mock/reset');
		const big = await call('PUT', '/api/integrations/orders/draft', { source: `flow a {}\n#${'x'.repeat(512 * 1024)}` });

		expect(big.status).toBe(413);
		expect(check(big.body, 'Problem')).toEqual([]);
		// One that fits, escaped in JSON to more than 512 KiB, is taken.
		const quoted = await call('PUT', '/api/integrations/orders/draft', { source: `flow a {}\n#${'"'.repeat(450 * 1024)}` });
		expect(quoted.status).toBe(200);
	});

	it('the hooks queue a one-time failure for a read, answered once with its code', async () => {
		await call('POST', '/__mock/reset');
		for (const [route, path] of [
			['draft', '/api/integrations/orders/draft'],
			['versions', '/api/integrations/orders/versions'],
			['version', '/api/integrations/orders/versions/1'],
			['catalog', '/api/catalog/timer'],
			['diff', '/api/integrations/orders/diff?from=1&to=1']
		] as const) {
			await call('POST', '/__mock/fail-next', { route, status: 503, title: 'Service Unavailable', code: 'workbench-unavailable' });

			const failed = await call('GET', path);
			expect(failed.status, route).toBe(503);
			expect(check(failed.body, 'Problem'), route).toEqual([]);
			expect(failed.body, route).toMatchObject({ code: 'workbench-unavailable' });
			expect((await call('GET', path)).status, route).not.toBe(503);
		}
		// A workbench that did not answer in time has its own code.
		await call('POST', '/__mock/fail-next', { route: 'draft', status: 503, title: 'Service Unavailable', code: 'workbench-timeout' });
		const slow = await call('GET', '/api/integrations/orders/draft');
		expect(slow.status).toBe(503);
		expect(check(slow.body, 'Problem')).toEqual([]);
		expect(slow.body).toMatchObject({ code: 'workbench-timeout' });
		expect((await call('POST', '/__mock/fail-next', { route: 'nope' })).status).toBe(400);
	});

	it('a deploy refused with 422 carries its diagnostics', async () => {
		await call('POST', '/__mock/reset');
		const diagnostics = [{ severity: 'error', code: 'unknown-option', message: 'timer: unknown option x', flow: 'intake', step: 'tick', option: 'x' }];
		await call('POST', '/__mock/fail-next', { route: 'deploy', status: 422, title: 'Unprocessable Entity', code: 'invalid-document', diagnostics });

		const refused = await call('POST', '/api/integrations/orders/deploy', { version: 1 });
		expect(refused.status).toBe(422);
		expect(check(refused.body, 'Problem')).toEqual([]);
		expect(refused.body).toMatchObject({ code: 'invalid-document', diagnostics });
	});

	it('the catalog: the list, an entry, and 404 for a step it does not have', async () => {
		const list = await call('GET', '/api/catalog');
		expect(list.status).toBe(200);
		expect(check(list.body, 'CatalogList')).toEqual([]);

		for (const name of ['timer', 'setheader', 'setbody', 'content', 'queue', 'flowlink', 'log']) {
			const entry = await call('GET', `/api/catalog/${name}`);
			expect(entry.status, name).toBe(200);
			expect(check(entry.body, 'CatalogEntry'), name).toEqual([]);
		}
		const missing = await call('GET', '/api/catalog/nosuch');
		expect(missing.status).toBe(404);
		expect(check(missing.body, 'Problem')).toEqual([]);
	});
});

// --- slice 3: the assistant, conversations, change requests -------------------

type Seen = { event: string; data: Record<string, unknown> };

/** Sends a message and reads the whole turn. */
async function turn(sessionId: string, text: string, context?: object) {
	const response = await fetch(`${base}/api/chat/sessions/${sessionId}/messages`, {
		method: 'POST',
		headers: { 'Content-Type': 'application/json' },
		body: JSON.stringify(context ? { text, context } : { text }),
		signal: AbortSignal.timeout(5000)
	});
	const type = response.headers.get('content-type') ?? '';
	if (!type.includes('text/event-stream')) {
		return { status: response.status, type, body: (await response.json()) as unknown, events: [] as Seen[], dropped: false };
	}
	const decoder = new SseDecoder();
	const events: Seen[] = [];
	let dropped = false;
	try {
		for await (const chunk of response.body as unknown as AsyncIterable<Uint8Array>) {
			for (const event of decoder.push(chunk)) events.push({ event: event.event, data: JSON.parse(event.data) as Record<string, unknown> });
		}
		for (const event of decoder.end()) events.push({ event: event.event, data: JSON.parse(event.data) as Record<string, unknown> });
	} catch {
		dropped = true;
	}
	return { status: response.status, type, body: undefined, events, dropped };
}

/** The checks of an event of a turn. */
function checkEvent(seen: Seen): string[] {
	return check(seen.data, 'ChatEvent');
}

async function newSession(): Promise<string> {
	const created = await call('POST', '/api/chat/sessions');
	expect(created.status).toBe(201);
	expect(check(created.body, 'ChatSession')).toEqual([]);
	return (created.body as { id: string }).id;
}

describe('slice 3: the mock answers with the shapes of the contract', () => {
	it('GET /api/assistant: available, and not with a reason when told so', async () => {
		await call('POST', '/__mock/reset');
		const yes = await call('GET', '/api/assistant');
		expect(yes.status).toBe(200);
		expect(check(yes.body, 'AssistantStatus')).toEqual([]);
		expect(yes.body).toMatchObject({ available: true });

		await call('POST', '/__mock/assistant', { available: false, reason: 'No credentials.' });
		const no = await call('GET', '/api/assistant');
		expect(check(no.body, 'AssistantStatus')).toEqual([]);
		expect(no.body).toEqual({ available: false, reason: 'No credentials.' });

		const refused = await turn(await newSession(), 'hello');
		expect(refused.status).toBe(503);
		expect(check(refused.body, 'Problem')).toEqual([]);
		await call('POST', '/__mock/reset');
	});

	it('conversations: create, list newest first, read, delete, and 404', async () => {
		await call('POST', '/__mock/reset');
		const first = await newSession();
		const second = await newSession();
		await new Promise((resolve) => setTimeout(resolve, 5));
		await turn(first, 'hello there');

		const list = await call('GET', '/api/chat/sessions');
		expect(list.status).toBe(200);
		expect(check(list.body, 'ChatSessionList')).toEqual([]);
		expect((list.body as { sessions: { id: string; title: string }[] }).sessions.map((session) => session.id)).toEqual([first, second]);

		const detail = await call('GET', `/api/chat/sessions/${first}`);
		expect(check(detail.body, 'ChatSessionDetail')).toEqual([]);
		expect(detail.body).toMatchObject({ title: 'hello there', running: false });
		expect((detail.body as { messages: { role: string }[] }).messages.map((message) => message.role)).toEqual(['user', 'assistant']);

		expect((await call('DELETE', `/api/chat/sessions/${second}`)).status).toBe(204);
		for (const [method, route] of [
			['GET', `/api/chat/sessions/${second}`],
			['DELETE', `/api/chat/sessions/${second}`],
			['GET', '/api/changes/nope'],
			['POST', '/api/changes/nope/approve']
		] as const) {
			const missing = await call(method, route, method === 'POST' ? { payloadHash: 'x' } : undefined);
			expect(missing.status, route).toBe(404);
			expect(check(missing.body, 'Problem'), route).toEqual([]);
		}
	});

	it('a turn: turn.start first, one turn.end last, every event a ChatEvent; the context is kept', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		const answer = await turn(id, 'what is failing', { route: '/', filter: { states: ['failed'] } });

		expect(answer.status).toBe(200);
		expect(answer.type).toContain('text/event-stream');
		expect(answer.events[0]?.event).toBe('turn.start');
		expect(answer.events.at(-1)?.event).toBe('turn.end');
		expect(answer.events.filter((event) => event.event === 'turn.end')).toHaveLength(1);
		for (const event of answer.events) expect(checkEvent(event), event.event).toEqual([]);

		const names = answer.events.map((event) => event.event);
		expect(names).toContain('text.delta');
		expect(answer.events.find((event) => event.event === 'ui.directive')?.data.directive).toEqual({
			action: 'filterTiles',
			filter: { states: ['failed'] }
		});
		expect(answer.events.find((event) => event.event === 'tool.start')?.data.tool).not.toHaveProperty('ok');
		expect(answer.events.find((event) => event.event === 'turn.end')?.data).toMatchObject({ stopReason: 'end' });

		const detail = (await call('GET', `/api/chat/sessions/${id}`)).body as { messages: { role: string; text: string; context?: unknown }[] };
		expect(check(detail, 'ChatSessionDetail')).toEqual([]);
		expect(detail.messages[0]?.context).toEqual({ route: '/', filter: { states: ['failed'] } });
		const text = answer.events.filter((event) => event.event === 'text.delta').map((event) => event.data.text).join('');
		expect(detail.messages[1]?.text).toBe(text);
		expect(text).toContain('EDI inbound');
	});

	it('open orders intake: a directive open; fail: a failed tool call and stopReason error', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		const open = await turn(id, 'open orders intake');
		expect(open.events.find((event) => event.event === 'ui.directive')?.data.directive).toEqual({
			action: 'open',
			integration: 'orders',
			flow: 'intake'
		});

		const fail = await turn(id, 'fail');
		for (const event of fail.events) expect(checkEvent(event), event.event).toEqual([]);
		expect(fail.events.find((event) => event.event === 'tool.end')?.data.tool).toMatchObject({ ok: false, error: expect.any(String) });
		expect(fail.events.at(-1)?.data).toMatchObject({ stopReason: 'error', error: expect.any(String) });
		// The error text is stored with the message, so that it shows after a reload.
		const stored = (await call('GET', `/api/chat/sessions/${id}`)).body as { messages: { stopReason?: string; error?: string }[] };
		expect(check(stored, 'ChatSessionDetail')).toEqual([]);
		expect(stored.messages.at(-1)).toMatchObject({ stopReason: 'error', error: fail.events.at(-1)?.data.error });
	});

	it('400 for an empty message; 409 while a turn runs', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		const empty = await turn(id, '');
		expect(empty.status).toBe(400);
		expect(check(empty.body, 'Problem')).toEqual([]);

		const [one, two] = await Promise.all([
			turn(id, 'what is failing'),
			new Promise((resolve) => setTimeout(resolve, 2)).then(() => turn(id, 'again'))
		]);
		expect(one.status).toBe(200);
		expect(two.status).toBe(409);
		expect(check(two.body, 'Problem')).toEqual([]);
	});

	it('deploy orders v2: none before version 2 exists; then a change request with a full review, on the turn and on /api/events', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		const before = await turn(id, 'deploy orders v2');
		expect(before.events.some((event) => event.event === 'change.created')).toBe(false);

		await call('POST', '/__mock/integrations/orders/version', { message: 'v2' });
		const fleetEvents = events((seen) => seen.some((event) => event.event === 'change.updated'));
		await new Promise((resolve) => setTimeout(resolve, 50));
		const proposal = await turn(id, 'deploy orders v2');
		for (const event of proposal.events) expect(checkEvent(event), event.event).toEqual([]);
		const created = proposal.events.find((event) => event.event === 'change.created')?.data.change as Record<string, unknown> & {
			id: string;
			review: {
				diff?: { added: number };
				tests: { failed: number; results: { passed: boolean; failures?: string[] }[] };
				capabilitiesAdded: unknown[];
			};
		};
		expect(check(created, 'ChangeRequest')).toEqual([]);
		expect(created).toMatchObject({ kind: 'deploy', version: 2, status: 'pending', sessionId: id });
		expect(created.review.diff?.added).toBeGreaterThan(0);
		expect(created.review.tests.failed).toBe(1);
		expect(created.review.tests.results.filter((result) => !result.passed)[0]?.failures).toHaveLength(1);
		expect(created.review.capabilitiesAdded).toHaveLength(1);
		const toolEnd = proposal.events.filter((event) => event.event === 'tool.end').at(-1)?.data.tool;
		expect(toolEnd).toMatchObject({ tier: 'mutate', changeId: created.id });

		// The event and the list leave the diff out; the change request itself carries it.
		const updated = (await fleetEvents).seen.find((event) => event.event === 'change.updated');
		expect(check(updated?.data, 'ChangeRequest')).toEqual([]);
		expect((updated?.data as { review: object }).review).not.toHaveProperty('diff');

		const pending = await call('GET', '/api/changes?status=pending');
		expect(check(pending.body, 'ChangeRequestList')).toEqual([]);
		const listed = (pending.body as { changes: { id: string; review: object }[] }).changes;
		expect(listed.map((change) => change.id)).toEqual([created.id]);
		expect(listed[0]?.review).not.toHaveProperty('diff');
		const whole = (await call('GET', `/api/changes/${created.id}`)).body as { review: { diff: { lines: { op: string }[]; added: number } } };
		expect(check(whole, 'ChangeRequest')).toEqual([]);
		// Bounded: the changed lines and their context, not every line of both texts.
		const lines = whole.review.diff.lines;
		expect(lines.filter((line) => line.op !== 'equal').length).toBeGreaterThan(0);
		expect(lines.length).toBeLessThanOrEqual(lines.filter((line) => line.op !== 'equal').length * 7);
	});

	it('start ticker: a play review with the deployed version, its validation and capabilities', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/integrations/ticker/state', { state: 'stopped' });
		const id = await newSession();
		const proposal = await turn(id, 'start ticker');
		const change = proposal.events.find((event) => event.event === 'change.created')?.data.change as {
			kind: string;
			review: { toVersion?: number; validation?: object; capabilities: unknown[] };
		};
		expect(check(change, 'ChangeRequest')).toEqual([]);
		expect(change.kind).toBe('play');
		expect(change.review.toVersion).toBe(1);
		expect(change.review.validation).toBeDefined();
		expect(change.review.capabilities.length).toBeGreaterThan(0);
	});

	it('chat.updated: a conversation made, a turn starting and ending, a conversation deleted', async () => {
		await call('POST', '/__mock/reset');
		const seen = events((all) => all.filter((event) => event.event === 'chat.updated').length >= 4, 4000);
		await new Promise((resolve) => setTimeout(resolve, 50));
		const id = await newSession();
		await turn(id, 'hello');
		await call('DELETE', `/api/chat/sessions/${id}`);
		const updates = (await seen).seen.filter((event) => event.event === 'chat.updated').map((event) => event.data as Record<string, unknown>);

		for (const update of updates) expect(check(update, 'ChatSession')).toEqual([]);
		expect(updates.map((update) => [update.id, update.running, update.deleted ?? false])).toEqual([
			[id, false, false],
			[id, true, false],
			[id, false, false],
			[id, false, true]
		]);
	});

	it('a reject reason longer than 500 characters is refused with 400', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		const stop = await turn(id, 'stop ticker');
		const change = stop.events.find((event) => event.event === 'change.created')?.data.change as { id: string };
		const refused = await call('POST', `/api/changes/${change.id}/reject`, { reason: 'x'.repeat(501) });
		expect(refused.status).toBe(400);
		expect(check(refused.body, 'Problem')).toEqual([]);
		expect((await call('POST', `/api/changes/${change.id}/reject`, { reason: 'x'.repeat(500) })).status).toBe(200);
	});

	it('approve: a wrong hash is 409; the right one executes, tells /api/events and the conversation; a second approval is 409', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/integrations/orders/version', {});
		const id = await newSession();
		const proposal = await turn(id, 'deploy orders v2');
		const change = proposal.events.find((event) => event.event === 'change.created')?.data.change as { id: string; payloadHash: string };

		const wrong = await call('POST', `/api/changes/${change.id}/approve`, { payloadHash: 'not it' });
		expect(wrong.status).toBe(409);
		expect(check(wrong.body, 'Problem')).toEqual([]);

		const fleetEvents = events((seen) => seen.some((event) => event.event === 'change.updated'));
		await new Promise((resolve) => setTimeout(resolve, 50));
		const approved = await call('POST', `/api/changes/${change.id}/approve`, { payloadHash: change.payloadHash });
		expect(approved.status).toBe(200);
		expect(check(approved.body, 'ChangeRequest')).toEqual([]);
		expect(approved.body).toMatchObject({ status: 'executed', outcome: expect.any(String), decidedAt: expect.any(String) });
		expect((await fleetEvents).seen.find((event) => event.event === 'change.updated')?.data).toMatchObject({
			id: change.id,
			status: 'executed'
		});
		expect((await call('GET', '/api/integrations/orders')).body).toMatchObject({ version: 2 });

		const detail = (await call('GET', `/api/chat/sessions/${id}`)).body as { messages: { role: string; text: string }[] };
		expect(check(detail, 'ChatSessionDetail')).toEqual([]);
		expect(detail.messages.at(-1)).toMatchObject({ role: 'note' });

		const again = await call('POST', `/api/changes/${change.id}/approve`, { payloadHash: change.payloadHash });
		expect(again.status).toBe(409);
		expect(check(again.body, 'Problem')).toEqual([]);
	});

	it('a stale approval is refused with 409 and the request becomes stale; reject takes a reason', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		const stop = await turn(id, 'stop ticker');
		const change = stop.events.find((event) => event.event === 'change.created')?.data.change as { id: string; payloadHash: string };
		expect(check(change, 'ChangeRequest')).toEqual([]);

		await call('POST', '/__mock/changes/stale-next');
		const stale = await call('POST', `/api/changes/${change.id}/approve`, { payloadHash: change.payloadHash });
		expect(stale.status).toBe(409);
		expect(check(stale.body, 'Problem')).toEqual([]);
		expect((await call('GET', `/api/changes/${change.id}`)).body).toMatchObject({ status: 'stale' });

		const second = await turn(id, 'stop ticker');
		const other = second.events.find((event) => event.event === 'change.created')?.data.change as { id: string };
		const rejected = await call('POST', `/api/changes/${other.id}/reject`, { reason: 'Not during the demo' });
		expect(rejected.status).toBe(200);
		expect(check(rejected.body, 'ChangeRequest')).toEqual([]);
		expect(rejected.body).toMatchObject({ status: 'rejected' });
		expect((await call('GET', '/api/integrations/ticker')).body).toMatchObject({ desiredState: 'running' });
		const detail = (await call('GET', `/api/chat/sessions/${id}`)).body as { messages: { role: string; text: string }[] };
		expect(detail.messages.at(-1)?.text).toContain('Not during the demo');
		expect((await call('POST', `/api/changes/${other.id}/reject`, {})).status).toBe(409);

		const all = await call('GET', '/api/changes');
		expect(check(all.body, 'ChangeRequestList')).toEqual([]);
		expect((await call('GET', '/api/changes?status=pending')).body).toEqual({ changes: [] });
	});

	it('a dropped stream: the turn goes on and is stored whole', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		await call('POST', '/__mock/chat/drop-next', { after: 3 });
		const dropped = await turn(id, 'what is failing');
		expect(dropped.events.some((event) => event.event === 'turn.end')).toBe(false);
		expect(dropped.events.length).toBeLessThanOrEqual(3);

		await new Promise((resolve) => setTimeout(resolve, 50));
		const detail = (await call('GET', `/api/chat/sessions/${id}`)).body as {
			running: boolean;
			messages: { role: string; text: string; stopReason?: string }[];
		};
		expect(check(detail, 'ChatSessionDetail')).toEqual([]);
		expect(detail.running).toBe(false);
		expect(detail.messages.at(-1)).toMatchObject({ role: 'assistant', stopReason: 'end' });
		expect(detail.messages.at(-1)?.text).toContain('EDI inbound');
	});
});

// --- slice 4: scaling, rollouts, instances --------------------------------------

type Rollout = {
	fromVersion?: number;
	toVersion: number;
	phase: string;
	reason?: string;
	updated?: number;
	ready?: number;
	startedAt: string;
	endedAt?: string;
};
type Summary = {
	id: string;
	version: number;
	state: string;
	desiredState: string;
	updatedAt: string;
	replicas: { desired: number; ready: number; wanted: number };
	scaling: { class: string; reason?: string; minReplicas: number; maxReplicas: number };
	rollout?: Rollout;
};
type Detail = Summary & { instances: { id: string; version?: number; node?: string; state: string; restarts: number }[] };

async function detailOf(id: string): Promise<Detail> {
	const answer = await call('GET', `/api/integrations/${id}`);
	expect(check(answer.body, 'IntegrationDetail')).toEqual([]);
	return answer.body as Detail;
}

describe('slice 4: the mock answers with the shapes of the contract', () => {
	it('every summary carries its scaling by the rule: timers are singletons, the AS2 receiver scales', async () => {
		await call('POST', '/__mock/reset');
		const { integrations } = (await call('GET', '/api/integrations')).body as { integrations: Summary[] };
		const byId = new Map(integrations.map((summary) => [summary.id, summary]));

		const off = { enabled: false, targetInFlight: 10, cooldownSeconds: 60 };
		expect(byId.get('ticker')?.scaling).toEqual({ class: 'singleton', reason: 'flow main, source tick (timer)', minReplicas: 1, maxReplicas: 1, autoscale: off });
		// examples/orders.dil starts with a timer: a singleton too.
		expect(byId.get('orders')?.scaling).toEqual({ class: 'singleton', reason: 'flow intake, source tick (timer)', minReplicas: 1, maxReplicas: 1, autoscale: off });
		expect(byId.get('pricing')?.scaling).toEqual({ class: 'scalable', minReplicas: 1, maxReplicas: 5, autoscale: off });
		expect(integrations.filter((summary) => summary.scaling.class === 'scalable').map((summary) => summary.id)).toEqual(['pricing']);
		expect(byId.get('pricing')?.replicas).toEqual({ desired: 2, ready: 2, wanted: 2 });
		expect(byId.get('invoices')?.replicas).toEqual({ desired: 0, ready: 0, wanted: 1 });

		const version = (await call('GET', '/api/integrations/pricing/versions/2')).body as { source: string };
		expect(version.source).toContain('as2:pricing(port: 4080, timeout: 2000) as receive');
	});

	it('the detail lists instances with their version and node, as pods', async () => {
		await call('POST', '/__mock/reset');
		const pricing = await detailOf('pricing');

		expect(pricing.instances).toHaveLength(2);
		for (const instance of pricing.instances) {
			expect(instance).toMatchObject({ version: 2, state: 'ready', restarts: 0, node: expect.any(String) });
			expect(instance.id).toMatch(/^pricing-v2-/);
		}
		expect(new Set(pricing.instances.map((instance) => instance.id)).size).toBe(2);
		expect((await detailOf('invoices')).instances).toEqual([]);
	});

	it('POST scale: 202 with the summary; instances are added, then removed, a step at a time, running throughout', async () => {
		await call('POST', '/__mock/reset');
		const up = await call('POST', '/api/integrations/pricing/scale', { replicas: 4 });
		expect(up.status).toBe(202);
		expect(check(up.body, 'IntegrationSummary')).toEqual([]);
		expect(up.body).toMatchObject({ replicas: { desired: 4, wanted: 4 } });

		const states = new Set<string>();
		await expect
			.poll(async () => {
				const detail = await detailOf('pricing');
				states.add(detail.state);
				return detail.instances.filter((instance) => instance.state === 'ready').length;
			})
			.toBe(4);
		// While it scales up, fewer than desired are ready, and it runs.
		expect([...states]).toEqual(['running']);
		expect((await detailOf('pricing')).replicas).toEqual({ desired: 4, ready: 4, wanted: 4 });

		// The same number again changes nothing.
		const before = (await detailOf('pricing')).updatedAt;
		await call('POST', '/api/integrations/pricing/scale', { replicas: 4 });
		expect((await detailOf('pricing')).updatedAt).toBe(before);

		await call('POST', '/api/integrations/pricing/scale', { replicas: 1 });
		await expect.poll(async () => (await detailOf('pricing')).instances.length).toBe(1);
		expect((await detailOf('pricing')).replicas).toEqual({ desired: 1, ready: 1, wanted: 1 });
	});

	it('POST scale: 409 singleton naming its source, 400 out-of-bounds, 400 for what is not a number of replicas, each with its field', async () => {
		await call('POST', '/__mock/reset');
		const singleton = await call('POST', '/api/integrations/orders/scale', { replicas: 2 });
		expect(singleton.status).toBe(409);
		expect(singleton.type).toBe('application/problem+json');
		expect(check(singleton.body, 'Problem')).toEqual([]);
		expect(singleton.body).toMatchObject({ code: 'singleton', field: 'replicas', detail: expect.stringContaining('flow intake, source tick (timer)') });

		const outside = await call('POST', '/api/integrations/pricing/scale', { replicas: 9 });
		expect(outside.status).toBe(400);
		expect(check(outside.body, 'Problem')).toEqual([]);
		expect(outside.body).toMatchObject({ code: 'out-of-bounds', field: 'replicas', detail: expect.stringContaining('1 to 5') });

		for (const replicas of [0, 101, 'x', 1.5]) {
			const bad = await call('POST', '/api/integrations/pricing/scale', { replicas });
			expect(bad.status, String(replicas)).toBe(400);
			expect(check(bad.body, 'Problem')).toEqual([]);
		}
		expect((await call('POST', '/api/integrations/nope/scale', { replicas: 1 })).status).toBe(404);
	});

	it('wanted is kept across Stop and Play: 0 desired while stopped, scaled while stopped, started by Play', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/api/integrations/pricing/stop');
		await expect.poll(async () => (await detailOf('pricing')).state).toBe('stopped');
		expect((await detailOf('pricing')).replicas).toEqual({ desired: 0, ready: 0, wanted: 2 });

		const whileStopped = await call('POST', '/api/integrations/pricing/scale', { replicas: 3 });
		expect(whileStopped.status).toBe(202);
		expect(whileStopped.body).toMatchObject({ replicas: { desired: 0, wanted: 3 } });

		const play = await call('POST', '/api/integrations/pricing/play');
		expect(play.body).toMatchObject({ replicas: { desired: 3, ready: 0, wanted: 3 } });
		await expect.poll(async () => (await detailOf('pricing')).replicas).toEqual({ desired: 3, ready: 3, wanted: 3 });
	});

	it('PUT scaling: 200 with the new bounds, the number brought within them; 409 for a singleton; 400 for bounds that cross, with their fields', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/api/integrations/pricing/scale', { replicas: 4 });

		const set = await call('PUT', '/api/integrations/pricing/scaling', { minReplicas: 2, maxReplicas: 3 });
		expect(set.status).toBe(200);
		expect(check(set.body, 'IntegrationSummary')).toEqual([]);
		expect(set.body).toMatchObject({ scaling: { class: 'scalable', minReplicas: 2, maxReplicas: 3 }, replicas: { desired: 3, wanted: 3 } });

		const singleton = await call('PUT', '/api/integrations/ticker/scaling', { minReplicas: 1, maxReplicas: 3 });
		expect(singleton.status).toBe(409);
		expect(check(singleton.body, 'Problem')).toEqual([]);
		expect(singleton.body).toMatchObject({ code: 'singleton', field: 'maxReplicas' });

		const crossed = await call('PUT', '/api/integrations/pricing/scaling', { minReplicas: 4, maxReplicas: 2 });
		expect(crossed.status).toBe(400);
		expect(check(crossed.body, 'Problem')).toEqual([]);
		expect(crossed.body).toMatchObject({ field: 'maxReplicas' });
		const low = await call('PUT', '/api/integrations/pricing/scaling', { minReplicas: 0, maxReplicas: 2 });
		expect(low.status).toBe(400);
		expect(low.body).toMatchObject({ field: 'minReplicas' });
		expect((await call('POST', '/api/integrations/pricing/scaling', { minReplicas: 1, maxReplicas: 2 })).status).toBe(405);
	});

	it('a deploy rolls out one instance at a time, counting updated and ready; once complete, the summary keeps it', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/api/integrations/pricing/scale', { replicas: 3 });
		await expect.poll(async () => (await detailOf('pricing')).replicas.ready).toBe(3);
		await call('POST', '/__mock/integrations/pricing/version', {});

		const deployed = await call('POST', '/api/integrations/pricing/deploy', { version: 3 });
		expect(check(deployed.body, 'IntegrationSummary')).toEqual([]);
		expect(deployed.body).toMatchObject({ version: 3, rollout: { fromVersion: 2, toVersion: 3, phase: 'progressing' } });
		expect((deployed.body as Summary).rollout).not.toHaveProperty('endedAt');

		const versions = new Set<string>();
		const counts = new Set<string>();
		await expect
			.poll(async () => {
				const detail = await detailOf('pricing');
				// Never fewer ready than wanted while it rolls.
				if (detail.rollout?.phase === 'progressing') expect(detail.replicas.ready).toBeGreaterThanOrEqual(3);
				versions.add([...new Set(detail.instances.map((instance) => instance.version))].sort().join(','));
				const fresh = detail.instances.filter((instance) => instance.version === 3);
				expect(detail.rollout?.updated).toBe(fresh.length);
				expect(detail.rollout?.ready).toBe(fresh.filter((instance) => instance.state === 'ready').length);
				counts.add(`${detail.rollout?.ready}`);
				return detail.rollout?.phase;
			})
			.toBe('complete');
		expect(versions).toContain('2,3');
		expect(counts).toContain('1');
		const done = await detailOf('pricing');
		expect(done.rollout).toMatchObject({ fromVersion: 2, toVersion: 3, phase: 'complete', updated: 3, ready: 3, endedAt: expect.any(String) });
		expect(done.instances.map((instance) => [instance.version, instance.state])).toEqual([
			[3, 'ready'],
			[3, 'ready'],
			[3, 'ready']
		]);
	});

	it('a deploy that never becomes ready is reverted: the version before it again, the rollout reverted with the reason', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/integrations/pricing/version', {});
		const reason = 'v3 was not ready within 2m: runtime exited with status 1 <b>boom</b>';
		expect((await call('POST', '/__mock/integrations/pricing/revert-next', { reason, afterMs: 300 })).status).toBe(200);

		await call('POST', '/api/integrations/pricing/deploy', { version: 3 });
		await expect.poll(async () => (await detailOf('pricing')).rollout?.phase).toBe('reverted');
		const reverted = await detailOf('pricing');
		expect(reverted).toMatchObject({ version: 2, latestVersion: 3, rollout: { fromVersion: 2, toVersion: 3, phase: 'reverted', reason } });
		expect(reverted.rollout?.endedAt).toEqual(expect.any(String));
		await expect
			.poll(async () => (await detailOf('pricing')).instances.map((instance) => [instance.version, instance.state]))
			.toEqual([
				[2, 'ready'],
				[2, 'ready']
			]);
		expect((await detailOf('pricing')).state).toBe('running');

		// It stays until the next deploy, which starts a new rollout.
		const again = await call('POST', '/api/integrations/pricing/deploy', { version: 3 });
		expect(again.body).toMatchObject({ rollout: { phase: 'progressing', toVersion: 3 } });
		await expect.poll(async () => (await detailOf('pricing')).rollout?.phase).toBe('complete');
	});

	it('a singleton is replaced old first; while its new instance keeps failing it is failed; reverted, it starts its old version again', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/integrations/ticker/version', {});
		await call('POST', '/__mock/integrations/ticker/revert-next', { afterMs: 300 });
		await call('POST', '/api/integrations/ticker/deploy', { version: 2 });

		const during = await detailOf('ticker');
		expect(during.instances.every((instance) => instance.version === 2)).toBe(true);
		await expect.poll(async () => (await detailOf('ticker')).state).toBe('failed');
		await expect.poll(async () => (await detailOf('ticker')).rollout?.phase).toBe('reverted');
		await expect.poll(async () => (await detailOf('ticker')).state).toBe('running');
		expect((await detailOf('ticker')).instances.map((instance) => instance.version)).toEqual([1]);
	});

	it('a deploy of a stopped integration changes only the version; the summary keeps the last rollout', async () => {
		await call('POST', '/__mock/reset');
		const first = await call('POST', '/api/integrations/invoices/deploy', { version: 2 });
		expect(first.body).toMatchObject({ version: 2, state: 'stopped' });
		expect(first.body).not.toHaveProperty('rollout');

		await call('POST', '/__mock/integrations/pricing/version', {});
		await call('POST', '/api/integrations/pricing/deploy', { version: 3 });
		await expect.poll(async () => (await detailOf('pricing')).rollout?.phase).toBe('complete');
		await call('POST', '/api/integrations/pricing/stop');
		const stopped = await call('POST', '/api/integrations/pricing/deploy', { version: 1 });
		expect(stopped.body).toMatchObject({ version: 1, rollout: { toVersion: 3, phase: 'complete' } });
	});

	it('fail-next takes the routes scale and scaling, with a field', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/fail-next', { route: 'scale', status: 400, title: 'Bad Request', detail: 'out', code: 'out-of-bounds', field: 'replicas' });
		const scale = await call('POST', '/api/integrations/pricing/scale', { replicas: 2 });
		expect(scale.status).toBe(400);
		expect(scale.body).toEqual({ title: 'Bad Request', status: 400, detail: 'out', code: 'out-of-bounds', field: 'replicas' });

		await call('POST', '/__mock/fail-next', { route: 'scaling', status: 409, title: 'Conflict', code: 'singleton' });
		const scaling = await call('PUT', '/api/integrations/pricing/scaling', { minReplicas: 1, maxReplicas: 2 });
		expect(scaling.status).toBe(409);
		expect(check(scaling.body, 'Problem')).toEqual([]);
	});

	it('deltas carry the scaling and the rollout as whole summaries', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/integrations/pricing/version', {});
		const stream = events((seen) =>
			seen.some((event) => (event.data as { changed?: Summary[] }).changed?.some((summary) => summary.rollout?.phase === 'progressing'))
		);
		await new Promise((resolve) => setTimeout(resolve, 50));
		await call('POST', '/api/integrations/pricing/deploy', { version: 3 });
		const { seen } = await stream;
		expect(seen.some((event) => (event.data as { changed?: Summary[] }).changed?.some((summary) => summary.rollout))).toBe(true);
		for (const event of seen.slice(1)) {
			if (event.event === 'fleet.delta') expect(check(event.data, 'FleetDelta')).toEqual([]);
		}
	});

	it('"scale pricing to 3": a change request of kind scale with the replicas and the scaling; approved, it runs 3', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		const proposal = await turn(id, 'scale pricing to 3');
		for (const event of proposal.events) expect(checkEvent(event), event.event).toEqual([]);
		const change = proposal.events.find((event) => event.event === 'change.created')?.data.change as {
			id: string;
			payloadHash: string;
			review: object;
		};
		expect(check(change, 'ChangeRequest')).toEqual([]);
		expect(change).toMatchObject({
			kind: 'scale',
			replicas: 3,
			status: 'pending',
			review: { fromReplicas: 2, toReplicas: 3, scaling: { class: 'scalable', minReplicas: 1, maxReplicas: 5 } }
		});

		const approved = await call('POST', `/api/changes/${change.id}/approve`, { payloadHash: change.payloadHash });
		expect(approved.status).toBe(200);
		expect(check(approved.body, 'ChangeRequest')).toEqual([]);
		expect(approved.body).toMatchObject({ status: 'executed' });
		await expect.poll(async () => (await detailOf('pricing')).replicas).toEqual({ desired: 3, ready: 3, wanted: 3 });

		// A singleton gets no proposal, and says why: orders starts with a timer.
		const refused = await turn(id, 'scale orders to 3');
		expect(refused.events.some((event) => event.event === 'change.created')).toBe(false);
		expect(refused.events.filter((event) => event.event === 'text.delta').map((event) => event.data.text).join('')).toContain('singleton');
	});
});

// --- slice 6: users, roles, tokens, attribution, autoscaling, the sentinel ---

/** A call with credentials: a session cookie or a bearer token, and any header. */
async function callWith(credentials: { cookie?: string; token?: string; headers?: Record<string, string> }, method: string, route: string, body?: unknown) {
	const headers: Record<string, string> = { ...(credentials.headers ?? {}) };
	if (body !== undefined) headers['Content-Type'] = 'application/json';
	if (credentials.cookie) headers.Cookie = credentials.cookie;
	if (credentials.token) headers.Authorization = `Bearer ${credentials.token}`;
	const response = await fetch(base + route, { method, headers, body: body === undefined ? undefined : JSON.stringify(body), redirect: 'manual' });
	const type = response.headers.get('content-type') ?? '';
	return {
		status: response.status,
		headers: response.headers,
		body: type.includes('json') ? ((await response.json()) as Record<string, unknown>) : await response.text()
	};
}

/** Signs in through /auth/login as a user with a role; answers the session cookie. */
async function signIn(id: string, role: string, name = id): Promise<string> {
	await call('POST', '/__mock/auth', { mode: 'oidc', signInAs: { id, name, roles: [role] } });
	const login = await callWith({}, 'GET', '/auth/login?redirect=%2Fi%2Forders');
	expect(login.status).toBe(302);
	expect(login.headers.get('location')).toBe('/i/orders');
	const cookie = login.headers.get('set-cookie') ?? '';
	expect(cookie).toMatch(/^aif_session=[^;]+; HttpOnly; SameSite=Lax; Path=\//);
	return cookie.split(';')[0]!;
}

async function makeToken(credentials: { cookie?: string }, roles: string[], name = 'script') {
	const made = await callWith(credentials, 'POST', '/api/tokens', { name, roles, expiresInDays: 30 });
	expect(made.status).toBe(201);
	expect(check(made.body, 'CreatedToken')).toEqual([]);
	return made.body as { id: string; token: string; roles: string[] };
}

describe('slice 6: sessions and roles', () => {
	it('open mode: the user local with every role; a token is its own', async () => {
		await call('POST', '/__mock/reset');
		const session = await call('GET', '/api/session');
		expect(session.status).toBe(200);
		expect(check(session.body, 'SessionInfo')).toEqual([]);
		expect(session.body).toEqual({ mode: 'open', authenticated: true, user: { id: 'local', name: 'local' }, roles: ['viewer', 'operator', 'approver', 'admin'], payloads: true });
		expect((await callWith({}, 'GET', '/auth/login')).status).toBe(404);

		const token = await makeToken({}, ['viewer']);
		expect(token.roles).toEqual(['viewer']);
		const asToken = await callWith({ token: token.token }, 'GET', '/api/session');
		expect(asToken.body).toMatchObject({ mode: 'open', authenticated: true, roles: ['viewer'], payloads: false, expiresAt: expect.any(String) });
		const refused = await callWith({ token: token.token }, 'POST', '/api/integrations/ticker/stop');
		expect(refused.status).toBe(403);
		expect(check(refused.body, 'Problem')).toEqual([]);
		expect(refused.body).toMatchObject({ code: 'forbidden', detail: expect.stringContaining('operator') });
	});

	it('oidc mode: 401 without a session, sign-in through /auth/login, roles completed, 403 naming the role, sign-out', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/auth', { mode: 'oidc' });

		expect((await call('GET', '/api/session')).body).toEqual({ mode: 'oidc', authenticated: false, roles: [], payloads: false });
		expect((await call('GET', '/api/health')).status).toBe(200);
		const refused = await callWith({}, 'GET', '/api/integrations');
		expect(refused.status).toBe(401);
		expect(check(refused.body, 'Problem')).toEqual([]);
		expect(refused.body).toMatchObject({ code: 'unauthenticated' });
		expect(refused.headers.get('www-authenticate')).toBe('Bearer realm="aif"');
		expect((await callWith({}, 'GET', '/api/events')).status).toBe(401);

		const cookie = await signIn('ann', 'approver', 'Ann Example');
		const session = await callWith({ cookie }, 'GET', '/api/session');
		expect(check(session.body, 'SessionInfo')).toEqual([]);
		expect(session.body).toMatchObject({
			mode: 'oidc',
			authenticated: true,
			user: { id: 'ann', name: 'Ann Example' },
			roles: ['viewer', 'operator', 'approver'],
			expiresAt: expect.any(String)
		});
		expect((await callWith({ cookie }, 'GET', '/api/integrations')).status).toBe(200);
		const admin = await callWith({ cookie }, 'PUT', '/api/sentinel', { enabled: true, intervalMinutes: 15 });
		expect(admin.status).toBe(403);
		expect(admin.body).toMatchObject({ code: 'forbidden', detail: expect.stringContaining('admin') });

		const out = await callWith({ cookie }, 'POST', '/auth/logout');
		expect(out.status).toBe(204);
		expect(out.headers.get('set-cookie')).toContain('Max-Age=0');
		expect((await callWith({ cookie }, 'GET', '/api/session')).body).toMatchObject({ authenticated: false });
		expect((await callWith({ cookie }, 'GET', '/api/integrations')).status).toBe(401);
	});

	it('the sign-in: a redirect that is not a path of the app is /; a refusal comes back as ?authError=; the issuer page', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/auth', { mode: 'oidc', signInAs: { id: 'bob', roles: ['viewer'] } });
		for (const redirect of ['//evil.example', 'https://evil.example', '/\\evil']) {
			const login = await callWith({}, 'GET', `/auth/login?redirect=${encodeURIComponent(redirect)}`);
			expect(login.headers.get('location'), redirect).toBe('/');
		}
		await call('POST', '/__mock/auth', { nextError: 'denied' });
		expect((await callWith({}, 'GET', '/auth/login?redirect=%2F')).headers.get('location')).toBe('/?authError=denied');

		await call('POST', '/__mock/auth', { signInAs: null });
		const toIssuer = await callWith({}, 'GET', '/auth/login?redirect=%2Ftokens');
		expect(toIssuer.headers.get('location')).toBe('/__mock/issuer?redirect=%2Ftokens');
		const page = await callWith({}, 'GET', '/__mock/issuer?redirect=%2Ftokens');
		expect(page.body).toContain('Mock identity provider');
		const submit = await callWith({}, 'GET', '/__mock/issuer/submit?redirect=%2Ftokens&id=cy&name=Cy&role=viewer&action=signin');
		const callback = await callWith({}, 'GET', submit.headers.get('location') ?? '');
		expect(callback.status).toBe(302);
		expect(callback.headers.get('location')).toBe('/tokens');
		const cookie = (callback.headers.get('set-cookie') ?? '').split(';')[0]!;
		expect((await callWith({ cookie }, 'GET', '/api/session')).body).toMatchObject({ user: { id: 'cy', name: 'Cy' }, roles: ['viewer'] });
		const cancelled = await callWith({}, 'GET', '/__mock/issuer/submit?redirect=%2F&action=cancel');
		expect((await callWith({}, 'GET', cancelled.headers.get('location') ?? '')).headers.get('location')).toBe('/?authError=denied');
	});

	it('a session that ends closes its stream, and the next request gets 401', async () => {
		await call('POST', '/__mock/reset');
		const cookie = await signIn('ann', 'viewer');
		const abort = new AbortController();
		const stream = await fetch(`${base}/api/events`, { headers: { Cookie: cookie }, signal: abort.signal });
		expect(stream.status).toBe(200);
		const reading = (async () => {
			try {
				for await (const _chunk of stream.body as unknown as AsyncIterable<Uint8Array>) {
					// read until it closes
				}
				return 'closed';
			} catch {
				return 'closed';
			}
		})();
		await call('POST', '/__mock/auth', { endSessions: true });
		expect(await Promise.race([reading, new Promise((resolve) => setTimeout(() => resolve('open'), 2000))])).toBe('closed');
		abort.abort();
		expect((await callWith({ cookie }, 'GET', '/api/integrations')).status).toBe(401);
	});
});

describe('slice 6: personal access tokens', () => {
	it('made once with its value, listed without it, used, refused for roles one lacks and from a token, deleted', async () => {
		await call('POST', '/__mock/reset');
		const cookie = await signIn('ann', 'operator', 'Ann');
		const made = await makeToken({ cookie }, ['operator'], 'deploy script');
		expect(made.token).toMatch(/^aif_pat_[\x21-\x7e]{1,64}$/);
		expect(made.roles).toEqual(['viewer', 'operator']);

		const listed = await callWith({ cookie }, 'GET', '/api/tokens');
		expect(check(listed.body, 'TokenList')).toEqual([]);
		const tokens = (listed.body as { tokens: Record<string, unknown>[] }).tokens;
		expect(tokens).toHaveLength(1);
		expect(tokens[0]).toMatchObject({ id: made.id, name: 'deploy script', user: { id: 'ann', name: 'Ann' } });
		expect(tokens[0]).not.toHaveProperty('token');
		expect(tokens[0]).not.toHaveProperty('lastUsedAt');

		expect((await callWith({ token: made.token }, 'GET', '/api/integrations')).status).toBe(200);
		const used = (await callWith({ cookie }, 'GET', '/api/tokens')).body as { tokens: { lastUsedAt?: string }[] };
		expect(used.tokens[0]?.lastUsedAt).toEqual(expect.any(String));

		const tooMuch = await callWith({ cookie }, 'POST', '/api/tokens', { name: 'x', roles: ['approver'], expiresInDays: 1 });
		expect(tooMuch.status).toBe(403);
		expect(tooMuch.body).toMatchObject({ code: 'forbidden', field: 'roles' });
		const fromToken = await callWith({ token: made.token }, 'POST', '/api/tokens', { name: 'x', roles: ['viewer'], expiresInDays: 1 });
		expect(fromToken.status).toBe(403);
		expect((await callWith({ cookie }, 'POST', '/api/tokens', { name: '', roles: ['viewer'], expiresInDays: 1 })).status).toBe(400);
		expect((await callWith({ cookie }, 'POST', '/api/tokens', { name: 'x', roles: ['viewer'], expiresInDays: 366 })).status).toBe(400);

		// Another user's token is not there to anyone but an admin; everyone's is an admin's to read.
		const bob = await signIn('bob', 'operator');
		expect((await callWith({ cookie: bob }, 'DELETE', `/api/tokens/${made.id}`)).status).toBe(404);
		expect((await callWith({ cookie: bob }, 'GET', '/api/tokens?user=*')).status).toBe(403);
		const admin = await signIn('ada', 'admin');
		const everyone = await callWith({ cookie: admin }, 'GET', '/api/tokens?user=*');
		expect((everyone.body as { tokens: unknown[] }).tokens).toHaveLength(1);
		expect(((await callWith({ cookie: admin }, 'GET', '/api/tokens?user=ann')).body as { tokens: unknown[] }).tokens).toHaveLength(1);

		expect((await callWith({ cookie }, 'DELETE', `/api/tokens/${made.id}`)).status).toBe(204);
		const gone = await callWith({ token: made.token }, 'GET', '/api/integrations');
		expect(gone.status).toBe(401);
		expect(gone.headers.get('www-authenticate')).toBe('Bearer realm="aif", error="invalid_token"');
		expect((await callWith({ token: made.token }, 'GET', '/api/session')).body).toMatchObject({ authenticated: false, roles: [] });
	});
});

describe('slice 6: ownership and attribution', () => {
	it("conversations belong to their owner: another user's is 404, an admin reads it and does not write to it", async () => {
		await call('POST', '/__mock/reset');
		const ann = await signIn('ann', 'operator', 'Ann');
		const created = await callWith({ cookie: ann }, 'POST', '/api/chat/sessions');
		expect(check(created.body, 'ChatSession')).toEqual([]);
		expect(created.body).toMatchObject({ kind: 'user', owner: { id: 'ann', name: 'Ann' } });
		const id = (created.body as { id: string }).id;

		const bob = await signIn('bob', 'operator');
		expect((await callWith({ cookie: bob }, 'GET', `/api/chat/sessions/${id}`)).status).toBe(404);
		expect(((await callWith({ cookie: bob }, 'GET', '/api/chat/sessions')).body as { sessions: unknown[] }).sessions).toEqual([]);
		expect((await callWith({ cookie: bob }, 'GET', '/api/chat/sessions?user=ann')).status).toBe(403);
		expect((await callWith({ cookie: bob }, 'POST', `/api/chat/sessions/${id}/messages`, { text: 'hi' })).status).toBe(404);

		const ada = await signIn('ada', 'admin');
		expect((await callWith({ cookie: ada }, 'GET', `/api/chat/sessions/${id}`)).status).toBe(200);
		const all = (await callWith({ cookie: ada }, 'GET', '/api/chat/sessions?user=*')).body as { sessions: { id: string }[] };
		expect(all.sessions.map((session) => session.id)).toEqual([id]);
		const write = await callWith({ cookie: ada }, 'POST', `/api/chat/sessions/${id}/messages`, { text: 'hi' });
		expect(write.status).toBe(403);
		expect(write.body).toMatchObject({ code: 'forbidden', detail: expect.stringContaining('owner') });
		expect((await callWith({ cookie: ada }, 'DELETE', `/api/chat/sessions/${id}`)).status).toBe(403);
	});

	it('a change request says who proposed it and who decided it; an operator withdraws only their own; a token decides nothing', async () => {
		await call('POST', '/__mock/reset');
		const ann = await signIn('ann', 'operator', 'Ann');
		const session = (await callWith({ cookie: ann }, 'POST', '/api/chat/sessions')).body as { id: string };
		await fetch(`${base}/api/chat/sessions/${session.id}/messages`, {
			method: 'POST',
			headers: { 'Content-Type': 'application/json', Cookie: ann },
			body: JSON.stringify({ text: 'stop ticker' })
		}).then((response) => response.text());
		const pending = (await callWith({ cookie: ann }, 'GET', '/api/changes?status=pending')).body as { changes: Record<string, unknown>[] };
		const change = pending.changes[0] as { id: string; payloadHash: string };
		expect(check(change, 'ChangeRequest')).toEqual([]);
		expect(change).toMatchObject({ requestedBy: { kind: 'assistant', user: { id: 'ann', name: 'Ann' } }, sessionId: session.id });

		const approveAsOperator = await callWith({ cookie: ann }, 'POST', `/api/changes/${change.id}/approve`, { payloadHash: change.payloadHash });
		expect(approveAsOperator.status).toBe(403);
		const bob = await signIn('bob', 'operator');
		const notHis = await callWith({ cookie: bob }, 'POST', `/api/changes/${change.id}/reject`, {});
		expect(notHis.status).toBe(403);
		expect(notHis.body).toMatchObject({ code: 'forbidden', detail: expect.stringContaining('approver') });

		await call('POST', '/__mock/auth', { mode: 'open' });
		const token = await makeToken({}, ['approver']);
		expect((await callWith({ token: token.token }, 'POST', `/api/changes/${change.id}/approve`, { payloadHash: change.payloadHash })).status).toBe(403);
		await call('POST', '/__mock/auth', { mode: 'oidc' });

		const withdrawn = await callWith({ cookie: ann }, 'POST', `/api/changes/${change.id}/reject`, { reason: 'not now' });
		expect(withdrawn.status).toBe(200);
		expect(check(withdrawn.body, 'ChangeRequest')).toEqual([]);
		expect(withdrawn.body).toMatchObject({ status: 'rejected', decidedBy: { id: 'ann', name: 'Ann' } });
	});

	it('notes and versions say on whose behalf', async () => {
		await call('POST', '/__mock/reset');
		const ann = await signIn('ann', 'operator', 'Ann');
		const note = await callWith({ cookie: ann }, 'PUT', '/api/integrations/orders/notes', { target: { flow: 'intake' }, markdown: 'Mine' });
		expect(check(note.body, 'Note')).toEqual([]);
		expect(note.body).toMatchObject({ author: 'human', by: 'Ann' });

		await callWith({ cookie: ann }, 'POST', '/api/integrations/orders/draft/edits', {
			edits: [{ op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value: 2500 }]
		});
		const saved = await callWith({ cookie: ann }, 'POST', '/api/integrations/orders/draft/save', {});
		expect(check(saved.body, 'VersionDetail')).toEqual([]);
		expect(saved.body).toMatchObject({ author: 'human', by: { id: 'ann', name: 'Ann' } });
		const list = (await callWith({ cookie: ann }, 'GET', '/api/integrations/orders/versions')).body as { versions: { by: object }[] };
		expect(list.versions.map((version) => version.by)).toEqual([{ id: 'ann', name: 'Ann' }, { id: 'local', name: 'local' }]);
	});
});

describe('slice 6: capabilities before deploy', () => {
	it('versions and valid drafts list their capabilities and the ungrantable ones; the detail its grants', async () => {
		await call('POST', '/__mock/reset');
		const version = await call('GET', '/api/integrations/pricing/versions/2');
		expect(check(version.body, 'VersionDetail')).toEqual([]);
		expect(version.body).toMatchObject({ capabilities: [{ flow: 'main', step: 'receive', kind: 'net.listen', target: ':4080' }], ungrantable: [] });
		const detail = await call('GET', '/api/integrations/pricing');
		expect(detail.body).toMatchObject({ grants: [{ kind: 'net.listen', target: ':4080' }], sandboxed: true });

		const source = ((await call('GET', '/api/integrations/orders/versions/1')).body as { source: string }).source;
		const draft = await call('PUT', '/api/integrations/orders/draft', { source: `# posts to \${host}\n${source}` });
		expect(check(draft.body, 'Draft')).toEqual([]);
		expect(draft.body).toMatchObject({
			validation: { valid: true },
			ungrantable: [{ kind: 'net.connect', target: '${host}:443' }]
		});
	});

	it('deploy and Play of a version the sandbox cannot grant answer 422 ungrantable with its capabilities', async () => {
		await call('POST', '/__mock/reset');
		const made = await call('POST', '/__mock/integrations/invoices/ungrantable-version', {});
		expect(check(made.body, 'VersionDetail')).toEqual([]);
		const number = (made.body as { number: number }).number;
		expect(made.body).toMatchObject({ ungrantable: [{ kind: 'net.connect', target: '${host}:443' }] });

		const refused = await call('POST', '/api/integrations/invoices/deploy', { version: number });
		expect(refused.status).toBe(422);
		expect(check(refused.body, 'Problem')).toEqual([]);
		expect(refused.body).toMatchObject({ code: 'ungrantable', capabilities: [{ kind: 'net.connect', target: '${host}:443' }] });
		expect((await call('GET', '/api/integrations/invoices')).body).toMatchObject({ version: 3 });

		// A version made before slice 6 that needs one: Play refuses it.
		await call('PUT', '/__mock/integrations/legacy', { name: 'Legacy', state: 'stopped', source: '# reaches ${host}\nflow main {}' });
		const play = await call('POST', '/api/integrations/legacy/play');
		expect(play.status).toBe(422);
		expect(play.body).toMatchObject({ code: 'ungrantable' });
	});
});

describe('slice 6: autoscaling', () => {
	it('is set with the bounds, steps to what is in flight, and goes off when a person scales, saying who', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/integrations/pricing/load', { inFlight: 35 });
		const on = await call('PUT', '/api/integrations/pricing/scaling', {
			minReplicas: 1,
			maxReplicas: 5,
			autoscale: { enabled: true, targetInFlight: 10, cooldownSeconds: 30 }
		});
		expect(on.status).toBe(200);
		expect(check(on.body, 'IntegrationSummary')).toEqual([]);
		expect(on.body).toMatchObject({ scaling: { autoscale: { enabled: true, targetInFlight: 10, cooldownSeconds: 30 } } });

		await expect.poll(async () => (await detailOf('pricing')).replicas.wanted).toBe(4);
		const stepped = (await call('GET', '/api/integrations/pricing')).body as { scaling: Record<string, unknown> };
		expect(check(stepped, 'IntegrationDetail')).toEqual([]);
		expect(stepped.scaling.lastAutoscale).toMatchObject({ from: 2, to: 4, reason: expect.stringContaining('target 10') });

		const scaled = await call('POST', '/api/integrations/pricing/scale', { replicas: 4 });
		expect(scaled.status).toBe(202);
		expect(scaled.body).toMatchObject({
			scaling: { autoscale: { enabled: false, disabled: { cause: 'scale', by: { id: 'local', name: 'local' } } }, lastAutoscale: { to: 4 } }
		});

		const again = await call('PUT', '/api/integrations/pricing/scaling', {
			minReplicas: 1,
			maxReplicas: 5,
			autoscale: { enabled: true, targetInFlight: 10, cooldownSeconds: 30 }
		});
		expect((again.body as { scaling: { autoscale: object } }).scaling.autoscale).toEqual({ enabled: true, targetInFlight: 10, cooldownSeconds: 30 });
	});

	it('a singleton cannot enable it (409); settings out of bounds are 400 with their field', async () => {
		await call('POST', '/__mock/reset');
		const singleton = await call('PUT', '/api/integrations/ticker/scaling', {
			minReplicas: 1,
			maxReplicas: 1,
			autoscale: { enabled: true, targetInFlight: 10, cooldownSeconds: 60 }
		});
		expect(singleton.status).toBe(409);
		expect(singleton.body).toMatchObject({ code: 'singleton' });
		const bad = await call('PUT', '/api/integrations/pricing/scaling', {
			minReplicas: 1,
			maxReplicas: 5,
			autoscale: { enabled: true, targetInFlight: 10, cooldownSeconds: 5 }
		});
		expect(bad.status).toBe(400);
		expect(bad.body).toMatchObject({ field: 'autoscale.cooldownSeconds' });
	});
});

describe('slice 6: the sentinel', () => {
	it('is off by default; an admin sets it; an operator runs it now; the run is told on the stream and kept as a conversation', async () => {
		await call('POST', '/__mock/reset');
		const first = await call('GET', '/api/sentinel');
		expect(check(first.body, 'SentinelStatus')).toEqual([]);
		expect(first.body).toEqual({ enabled: false, intervalMinutes: 15, running: false });

		const set = await call('PUT', '/api/sentinel', { enabled: true, intervalMinutes: 30 });
		expect(check(set.body, 'SentinelStatus')).toEqual([]);
		expect(set.body).toMatchObject({ enabled: true, intervalMinutes: 30, nextRunAt: expect.any(String) });
		expect((await call('PUT', '/api/sentinel', { enabled: true, intervalMinutes: 2 })).status).toBe(400);

		const told = events((seen) => seen.filter((event) => event.event === 'sentinel.updated').length >= 2);
		await new Promise((resolve) => setTimeout(resolve, 50));
		const run = await call('POST', '/api/sentinel/run');
		expect(run.status).toBe(202);
		expect(run.body).toMatchObject({ running: true, lastRunAt: expect.any(String) });
		const updates = (await told).seen.filter((event) => event.event === 'sentinel.updated');
		for (const update of updates) expect(check(update.data, 'SentinelStatus')).toEqual([]);
		expect(updates.at(-1)?.data).toMatchObject({ running: false, lastOutcome: { result: 'triaged', integrations: ['edi-inbound', 'ledger-sync'] } });

		const status = (await call('GET', '/api/sentinel')).body as { sessionId: string; lastOutcome: { notes: number; changes: string[] } };
		expect(status.lastOutcome.notes).toBe(2);
		expect(status.lastOutcome.changes).toHaveLength(1);
		const conversation = await call('GET', `/api/chat/sessions/${status.sessionId}`);
		expect(check(conversation.body, 'ChatSessionDetail')).toEqual([]);
		expect(conversation.body).toMatchObject({ kind: 'sentinel', messages: [{ role: 'note' }, { role: 'assistant' }] });
		expect(conversation.body).not.toHaveProperty('owner');
		const runs = (await call('GET', '/api/chat/sessions?kind=sentinel')).body as { sessions: { id: string }[] };
		expect(runs.sessions.map((session) => session.id)).toEqual([status.sessionId]);
		const change = (await call('GET', `/api/changes/${status.lastOutcome.changes[0]}`)).body;
		expect(change).toMatchObject({ kind: 'stop', integration: 'edi-inbound', requestedBy: { kind: 'sentinel' }, sessionId: status.sessionId });
		const notes = (await call('GET', '/api/integrations/edi-inbound/notes')).body as { notes: object[] };
		expect(notes.notes).toEqual([expect.objectContaining({ author: 'ai', by: 'sentinel' })]);

		// Without the assistant, Run now is refused and nothing runs.
		await call('POST', '/__mock/assistant', { available: false });
		expect((await call('POST', '/api/sentinel/run')).status).toBe(503);
	});
});

describe('slice 6: the MCP endpoint', () => {
	async function mcp(token: string | undefined, message: unknown, headers: Record<string, string> = {}) {
		return callWith({ token, headers: { 'Content-Type': 'application/json', ...headers } }, 'POST', '/mcp', message);
	}

	it("takes a token only; lists the tools the token's roles allow; a mutate tool makes a change request of kind mcp", async () => {
		await call('POST', '/__mock/reset');
		expect((await mcp(undefined, { jsonrpc: '2.0', id: 1, method: 'tools/list' })).status).toBe(401);
		const viewer = await makeToken({}, ['viewer']);
		const operator = await makeToken({}, ['operator']);

		const listed = await mcp(viewer.token, { jsonrpc: '2.0', id: 1, method: 'tools/list' });
		expect(listed.status).toBe(200);
		expect(check(listed.body, 'McpMessage')).toEqual([]);
		const tools = (listed.body as { result: { tools: { name: string; _meta: object }[] } }).result.tools;
		expect(tools.map((tool) => tool.name)).toEqual(['fleet_list']);
		expect(tools[0]?._meta).toEqual({ 'aif.dev/tier': 'read' });

		const hidden = await mcp(viewer.token, { jsonrpc: '2.0', id: 2, method: 'tools/call', params: { name: 'propose_scale', arguments: {} } });
		expect(hidden.body).toMatchObject({ error: { code: -32602, message: 'unknown tool: propose_scale' } });

		const proposed = await mcp(operator.token, {
			jsonrpc: '2.0',
			id: 3,
			method: 'tools/call',
			params: { name: 'propose_scale', arguments: { integration: 'pricing', replicas: 3 } }
		});
		const changeId = (proposed.body as { result: { structuredContent: { changeId: string } } }).result.structuredContent.changeId;
		const change = (await call('GET', `/api/changes/${changeId}`)).body;
		expect(check(change, 'ChangeRequest')).toEqual([]);
		expect(change).toMatchObject({ kind: 'scale', requestedBy: { kind: 'mcp', user: { id: 'local' } } });
		expect(change).not.toHaveProperty('sessionId');

		expect((await mcp(viewer.token, { jsonrpc: '2.0', method: 'notifications/initialized' })).status).toBe(202);
		expect((await mcp(viewer.token, [{ jsonrpc: '2.0', id: 1, method: 'tools/list' }])).status).toBe(400);
		expect((await mcp(viewer.token, { jsonrpc: '2.0', id: 1, method: 'tools/list' }, { Origin: 'http://evil.example' })).status).toBe(403);
	});
});

// --- slice 5: trace mode and replay -------------------------------------------

type TraceRow5 = { id: string; instance: string; messageId: string; flow: string; status: string; endedAt: string; failedAt?: string; replayed?: boolean };
type Transition = { state: string; flow: string; step?: string; status: string; parent?: string; exec?: string };

async function traces(id: string, query = '', credentials: { cookie?: string; token?: string } = {}) {
	const answer = await callWith(credentials, 'GET', `/api/integrations/${id}/traces${query}`);
	return answer as { status: number; headers: Headers; body: { traces: TraceRow5[]; instances: { instance: string; answered: boolean; reason?: string }[]; complete: boolean } & Record<string, unknown> };
}

async function failedOf(id = 'orders') {
	const list = await traces(id, '?status=failed');
	const failed = list.body.traces.find((trace) => !trace.replayed)!;
	const trace = (await call('GET', `/api/integrations/${id}/traces/${failed.id}?related=true`)).body as { transitions: Transition[] };
	const step = trace.transitions.find((transition) => transition.status === 'failed' && `${transition.flow}/${transition.step}` === failed.failedAt)!;
	return { failed, trace, step };
}

/** Reads the live stream of an integration until `enough` says so, doing `meanwhile` once it is open. */
async function traceEvents(id: string, query: string, meanwhile: () => Promise<unknown>, enough: (seen: Seen[]) => boolean, withinMs = 4000) {
	const abort = new AbortController();
	const timer = setTimeout(() => abort.abort(), withinMs);
	const response = await fetch(`${base}/api/integrations/${id}/trace-events${query}`, { signal: abort.signal });
	const seen: Seen[] = [];
	const decoder = new SseDecoder();
	let started = false;
	try {
		for await (const chunk of response.body as unknown as AsyncIterable<Uint8Array>) {
			for (const event of decoder.push(chunk)) seen.push({ event: event.event, data: JSON.parse(event.data) as Record<string, unknown> });
			if (!started) {
				started = true;
				await meanwhile();
			}
			if (enough(seen)) break;
		}
	} catch {
		// the time is up
	} finally {
		clearTimeout(timer);
		abort.abort();
	}
	return { seen, type: response.headers.get('content-type'), status: response.status };
}

describe('slice 5: tracing and the execution list', () => {
	it('the detail carries the tracing; PUT tracing sets the profile; off records nothing', async () => {
		await call('POST', '/__mock/reset');
		const detail = (await call('GET', '/api/integrations/orders')).body as { tracing: { profile: string; instances: { instance: string; oldest?: string; bytes: number }[] } };
		expect(check(detail, 'IntegrationDetail')).toEqual([]);
		expect(detail.tracing).toMatchObject({ profile: 'all', maxBytes: 536870912, retentionMs: 86400000, maxValueBytes: 262144 });
		expect(detail.tracing.instances).toHaveLength(1);
		expect(detail.tracing.instances[0]?.oldest).toEqual(expect.any(String));
		expect(detail.tracing.instances[0]?.bytes).toBeGreaterThan(0);

		const set = await call('PUT', '/api/integrations/orders/tracing', { profile: 'marked' });
		expect(set.status).toBe(200);
		expect(check(set.body, 'Tracing')).toEqual([]);
		expect(set.body).toMatchObject({ profile: 'marked' });
		const wrong = await call('PUT', '/api/integrations/orders/tracing', { profile: 'some' });
		expect(wrong.status).toBe(400);
		expect(check(wrong.body, 'Problem')).toEqual([]);

		await call('PUT', '/api/integrations/orders/tracing', { profile: 'off' });
		const none = await traces('orders');
		expect(check(none.body, 'TraceList')).toEqual([]);
		expect(none.body.traces).toEqual([]);
		expect(none.body.instances.every((instance) => instance.reason === 'no-history')).toBe(true);
	});

	it('the list: newest first, merged over two instances, filtered, with a failed execution', async () => {
		await call('POST', '/__mock/reset');
		const orders = await traces('orders');
		expect(orders.status).toBe(200);
		expect(check(orders.body, 'TraceList')).toEqual([]);
		const ended = orders.body.traces.map((trace) => trace.endedAt);
		expect(ended).toEqual([...ended].sort().reverse());
		expect(orders.body.complete).toBe(true);
		expect(orders.body.traces.some((trace) => trace.status === 'failed' && trace.failedAt === 'fulfil/ask-price')).toBe(true);
		expect(orders.body.traces.some((trace) => trace.status === 'handled')).toBe(true);

		const pricing = await traces('pricing');
		expect(check(pricing.body, 'TraceList')).toEqual([]);
		expect(new Set(pricing.body.traces.map((trace) => trace.instance)).size).toBe(2);

		const failed = await traces('orders', '?status=failed');
		expect(failed.body.traces.every((trace) => trace.status === 'failed')).toBe(true);
		const review = await traces('orders', '?flow=review');
		expect(review.body.traces.length).toBeGreaterThan(0);
		expect(review.body.traces.every((trace) => trace.flow === 'review')).toBe(true);
		const atStep = await traces('orders', '?flow=fulfil&step=ask-price');
		expect(atStep.body.traces.every((trace) => trace.flow === 'fulfil')).toBe(true);
		const message = await traces('orders', '?message=ORD-FAIL');
		expect(new Set(message.body.traces.map((trace) => trace.messageId))).toEqual(new Set(['ORD-FAIL']));
		expect((await traces('orders', '?limit=2')).body.traces).toHaveLength(2);
		for (const query of ['?limit=0', '?limit=201', '?status=broken', '?since=yesterday']) {
			const refused = await traces('orders', query);
			expect(refused.status, query).toBe(400);
			expect(check(refused.body, 'Problem')).toEqual([]);
		}
	});

	it('an instance that does not answer is listed with why, and the answer is still 200', async () => {
		await call('POST', '/__mock/reset');
		await call('POST', '/__mock/integrations/pricing/traces', { slow: true });
		const list = await traces('pricing');
		expect(list.status).toBe(200);
		expect(check(list.body, 'TraceList')).toEqual([]);
		expect(list.body.complete).toBe(false);
		expect(list.body.instances.filter((instance) => !instance.answered)).toEqual([{ instance: expect.any(String), answered: false, reason: 'timeout' }]);
		expect(new Set(list.body.traces.map((trace) => trace.instance)).size).toBe(1);
	});
});

describe('slice 5: an execution and its messages', () => {
	it('an execution: its transitions; with related, the flows its message reached', async () => {
		await call('POST', '/__mock/reset');
		const { failed } = await failedOf();
		const alone = await call('GET', `/api/integrations/orders/traces/${failed.id}`);
		expect(alone.status).toBe(200);
		expect(check(alone.body, 'Trace')).toEqual([]);
		const own = (alone.body as { transitions: Transition[] }).transitions;
		expect(new Set(own.map((transition) => transition.flow))).toEqual(new Set(['fulfil', 'price']));
		const related = (await call('GET', `/api/integrations/orders/traces/${failed.id}?related=true`)).body as { transitions: Transition[] };
		expect(check(related, 'Trace')).toEqual([]);
		expect(new Set(related.transitions.map((transition) => transition.flow))).toEqual(new Set(['intake', 'fulfil', 'price']));
		expect(related.transitions.find((transition) => transition.step === 'ask-price')).toMatchObject({ status: 'failed', error: expect.stringContaining('not a number') });

		const missing = await call('GET', '/api/integrations/orders/traces/nothing-here');
		expect(missing.status).toBe(404);
		expect(check(missing.body, 'Problem')).toEqual([]);
	});

	it('the message at a state, with its input: masked, incomplete and truncated values, and each body type', async () => {
		await call('POST', '/__mock/reset');
		const { failed, step } = await failedOf();
		const read = await call('GET', `/api/integrations/orders/traces/${failed.id}/states/${step.state}?parent=true`);
		expect(read.status).toBe(200);
		expect(check(read.body, 'TraceState')).toEqual([]);
		const state = read.body as { message: { headers: Record<string, unknown>; masked: string[]; bodyType: string }; parent: { state: string; message: object } };
		expect(state.message.headers.Authorization).toBe('***');
		expect(state.message.masked).toEqual(['Authorization']);
		expect(state.message.bodyType).toBe('json');
		expect(state.parent.state).toBe(step.parent);
		expect(check(state.parent.message, 'TraceMessage')).toEqual([]);

		// Handled: a value the history did not store.
		const handled = (await traces('orders', '?status=handled')).body.traces[0]!;
		const handledTrace = (await call('GET', `/api/integrations/orders/traces/${handled.id}`)).body as { transitions: Transition[] };
		const failedStep = handledTrace.transitions.find((transition) => transition.status === 'failed')!;
		const incomplete = (await call('GET', `/api/integrations/orders/traces/${handled.id}/states/${failedStep.state}`)).body as { message: { incomplete: string[]; headers: object } };
		expect(incomplete.message.incomplete).toEqual(['X-Attachment']);
		expect(incomplete.message.headers).not.toHaveProperty('X-Attachment');

		// A review with its body cut in the answer.
		const reviews = (await traces('orders', '?flow=review')).body.traces;
		let cut: { message: { truncated: { key: string; size: number; kept: number }[]; bodyType: string } } | undefined;
		for (const review of reviews) {
			const trace = (await call('GET', `/api/integrations/orders/traces/${review.id}`)).body as { transitions: Transition[] };
			const approve = trace.transitions.find((transition) => transition.step === 'approve')!;
			const at = (await call('GET', `/api/integrations/orders/traces/${review.id}/states/${approve.state}`)).body as typeof cut;
			if (at?.message.truncated.length) cut = at;
		}
		expect(cut?.message.truncated).toEqual([{ key: 'body', size: 300000, kept: 2048 }]);
		expect(cut?.message.bodyType).toBe('string');

		// pricing: base64 from its AS2 source, bytes after currencies; ticker: no body.
		const types = new Set<string>();
		for (const id of ['pricing', 'ticker']) {
			const one = (await traces(id)).body.traces[0]!;
			const trace = (await call('GET', `/api/integrations/${id}/traces/${one.id}`)).body as { transitions: Transition[] };
			for (const transition of trace.transitions) {
				const at = (await call('GET', `/api/integrations/${id}/traces/${one.id}/states/${transition.state}`)).body as { message: { bodyType: string } };
				expect(check(at, 'TraceState')).toEqual([]);
				types.add(at.message.bodyType);
			}
		}
		expect(types).toEqual(new Set(['base64', 'bytes', 'none']));
	});

	it('needs access to payloads: a user without it and a token get 403, and still read transitions', async () => {
		await call('POST', '/__mock/reset');
		const { failed, step } = await failedOf();
		const cookie = await signIn('vic', 'viewer', 'Vic');
		const session = await callWith({ cookie }, 'GET', '/api/session');
		expect(session.body).toMatchObject({ payloads: false, roles: ['viewer'] });
		expect((await callWith({ cookie }, 'GET', `/api/integrations/orders/traces/${failed.id}`)).status).toBe(200);
		const refused = await callWith({ cookie }, 'GET', `/api/integrations/orders/traces/${failed.id}/states/${step.state}`);
		expect(refused.status).toBe(403);
		expect(check(refused.body, 'Problem')).toEqual([]);
		expect(refused.body).toMatchObject({ code: 'forbidden', detail: 'needs access to payloads' });

		await call('POST', '/__mock/auth', { mode: 'oidc', signInAs: { id: 'pat', name: 'Pat', roles: ['operator'], payloads: true } });
		const login = await callWith({}, 'GET', '/auth/login?redirect=%2F');
		const patCookie = (login.headers.get('set-cookie') ?? '').split(';')[0]!;
		expect((await callWith({ cookie: patCookie }, 'GET', '/api/session')).body).toMatchObject({ payloads: true });
		expect((await callWith({ cookie: patCookie }, 'GET', `/api/integrations/orders/traces/${failed.id}/states/${step.state}`)).status).toBe(200);
		const token = await makeToken({ cookie: patCookie }, ['operator']);
		expect((await callWith({ token: token.token }, 'GET', '/api/session')).body).toMatchObject({ payloads: false });
		expect((await callWith({ token: token.token }, 'GET', `/api/integrations/orders/traces/${failed.id}/states/${step.state}`)).status).toBe(403);
	});

	it('what cannot be had: expired, instance-gone, trace-timeout and instance-unavailable, by hook', async () => {
		await call('POST', '/__mock/reset');
		const { failed, step } = await failedOf();
		const read = (path: string) => call('GET', `/api/integrations/orders/traces/${failed.id}${path}`);

		await call('POST', '/__mock/integrations/orders/traces', { timeout: 1 });
		const searching = await read('');
		expect(searching.status).toBe(503);
		expect(check(searching.body, 'Problem')).toEqual([]);
		expect(searching.body).toMatchObject({ code: 'trace-timeout' });
		expect((await read('')).status).toBe(200);

		await call('POST', '/__mock/integrations/orders/traces', { unavailable: 1 });
		expect((await read(`/states/${step.state}`)).body).toMatchObject({ status: 503, code: 'instance-unavailable' });

		await call('POST', '/__mock/integrations/orders/traces', { expire: failed.id });
		const expired = await read('');
		expect(expired.status).toBe(410);
		expect(check(expired.body, 'Problem')).toEqual([]);
		expect(expired.body).toMatchObject({ code: 'expired' });
		expect((await traces('orders')).body.traces.map((trace) => trace.id)).not.toContain(failed.id);

		const other = (await traces('orders')).body.traces[0]!;
		await call('POST', '/__mock/integrations/orders/traces', { gone: true });
		const gone = await call('GET', `/api/integrations/orders/traces/${other.id}`);
		expect(gone.status).toBe(410);
		expect(gone.body).toMatchObject({ code: 'instance-gone' });
		expect((await traces('orders')).body.traces).toEqual([]);
	});
});

describe('slice 5: replay', () => {
	it('a dry run first; a replay without its hash is 409 no-dry-run; with it, a new execution of the same message', async () => {
		await call('POST', '/__mock/reset');
		const { failed, step } = await failedOf();
		const route = `/api/integrations/orders/traces/${failed.id}/replay`;
		// The failed step again, on its input: its parent state, and the step as `from`.
		expect(step.parent).toEqual(expect.any(String));

		// Replayed as it was, it may fail the same way, and does.
		const plain = { state: step.parent, from: 'ask-price' };
		const plainDry = (await call('POST', route, { ...plain, dryRun: true })).body as { hash: string; item: { warnings?: string[]; step: string } };
		expect(plainDry.item).toMatchObject({ step: 'ask-price', warnings: ['Replayed as it was, it may fail the same way.'] });
		const again = (await call('POST', route, { ...plain, dryRun: false, dryRunHash: plainDry.hash })).body as { item: { outcome: string } };
		expect(again.item.outcome).toBe('failed');

		const request = { state: step.parent, from: 'ask-price', set: { amount: '70' } };
		const dry = await call('POST', route, { ...request, dryRun: true });
		expect(dry.status).toBe(200);
		expect(check(dry.body, 'ReplayReport')).toEqual([]);
		const report = dry.body as { hash: string; item: { messageId: string; flow: string; step: string; skipped?: string } };
		expect(report.item).toMatchObject({ messageId: 'ORD-FAIL', flow: 'fulfil', step: 'ask-price' });
		expect(report.item.skipped).toBeUndefined();

		const without = await call('POST', route, { ...request, dryRun: false });
		expect(without.status).toBe(409);
		expect(check(without.body, 'Problem')).toEqual([]);
		expect(without.body).toMatchObject({ code: 'no-dry-run' });
		// The hash of another request does not do.
		expect((await call('POST', route, { ...request, set: { amount: '71' }, dryRun: false, dryRunHash: report.hash })).body).toMatchObject({ code: 'no-dry-run' });

		const replayed = await call('POST', route, { ...request, dryRun: false, dryRunHash: report.hash });
		expect(replayed.status).toBe(200);
		expect(check(replayed.body, 'ReplayReport')).toEqual([]);
		const item = (replayed.body as { item: { outcome: string; traceId: string; steps: number } }).item;
		expect(item).toMatchObject({ outcome: 'completed', traceId: expect.any(String) });
		const list = (await traces('orders', '?message=ORD-FAIL')).body.traces;
		expect(list.find((trace) => trace.id === item.traceId)).toMatchObject({ replayed: true, status: 'completed', messageId: 'ORD-FAIL' });
		const related = (await call('GET', `/api/integrations/orders/traces/${item.traceId}?related=true`)).body as { exec: string; transitions: Transition[] };
		expect(check(related, 'Trace')).toEqual([]);
		expect(related.transitions.some((transition) => transition.status === 'failed')).toBe(true);
		// `exec` names the replay among the executions of its message; it began with `replayed`, entering at ask-price.
		const own = related.transitions.filter((transition) => transition.exec === related.exec);
		expect(own[0]).toMatchObject({ status: 'replayed', step: 'ask-price', parent: step.parent });
		expect(own.map((transition) => transition.step)).toContain('done');

		// Its last execution completed: a dry run now says it is skipped, and a replay runs nothing.
		const skipped = (await call('POST', route, { ...plain, dryRun: true })).body as { hash: string; item: { skipped?: string } };
		expect(skipped.item.skipped).toContain('last execution completed');
		const none = (await call('POST', route, { ...plain, dryRun: false, dryRunHash: skipped.hash })).body as { item: { outcome?: string; traceId?: string } };
		expect(none.item.outcome).toBeUndefined();
		expect(none.item.traceId).toBeUndefined();
	});

	it('without `from` it continues after the step that made the state; the input of a failed step replays whole', async () => {
		await call('POST', '/__mock/reset');
		const handled = (await traces('orders', '?status=handled')).body.traces[0]!;
		const trace = (await call('GET', `/api/integrations/orders/traces/${handled.id}`)).body as { transitions: Transition[] };
		const failedStep = trace.transitions.find((transition) => transition.status === 'failed')!;
		const route = `/api/integrations/orders/traces/${handled.id}/replay`;
		// make-order again, on its input (the state of amount), which the history holds whole.
		const dry = (await call('POST', route, { state: failedStep.parent, from: 'make-order', dryRun: true })).body as { hash: string; item: { error?: string } };
		expect(dry.item.error).toBeUndefined();
		const done = (await call('POST', route, { state: failedStep.parent, from: 'make-order', dryRun: false, dryRunHash: dry.hash })).body as { item: { outcome: string; traceId: string } };
		expect(done.item.outcome).toBe('completed');
		const replay = (await call('GET', `/api/integrations/orders/traces/${done.item.traceId}?related=true`)).body as { exec: string; transitions: Transition[] };
		const own = replay.transitions.filter((transition) => transition.exec === replay.exec).map((transition) => `${transition.step ?? '-'}:${transition.status}`);
		expect(own).toEqual(['make-order:replayed', 'make-order:completed', 'by-amount:routed', 'to-fulfil:completed', '-:exchange.completed']);
		// What it put on the queue went on in fulfil, another execution of the message.
		expect(replay.transitions.some((transition) => transition.flow === 'fulfil' && transition.step === 'done')).toBe(true);

		// Without `from`: after the step that made the state (amount), so make-order runs next.
		const after = (await call('POST', route, { state: failedStep.parent, dryRun: true })).body as { item: { step: string; after: boolean; skipped?: string } };
		expect(after.item).toMatchObject({ step: 'amount', after: true });
	});

	it('a state with a value left out: the dry run says why, the replay is 422 incomplete', async () => {
		await call('POST', '/__mock/reset');
		const handled = (await traces('orders', '?status=handled')).body.traces[0]!;
		const trace = (await call('GET', `/api/integrations/orders/traces/${handled.id}`)).body as { transitions: Transition[] };
		const state = trace.transitions.find((transition) => transition.status === 'failed')!.state;
		const route = `/api/integrations/orders/traces/${handled.id}/replay`;
		const dry = (await call('POST', route, { state, dryRun: true })).body as { hash: string; item: { error?: string } };
		expect(dry.item.error).toBe('values the history did not store: X-Attachment');
		const refused = await call('POST', route, { state, dryRun: false, dryRunHash: dry.hash });
		expect(refused.status).toBe(422);
		expect(check(refused.body, 'Problem')).toEqual([]);
		expect(refused.body).toMatchObject({ code: 'incomplete' });
	});

	it('corrections need access to payloads; *** and Message-Id are refused', async () => {
		await call('POST', '/__mock/reset');
		const { failed, step } = await failedOf();
		const route = `/api/integrations/orders/traces/${failed.id}/replay`;
		expect((await call('POST', route, { state: step.state, dryRun: true, set: { Authorization: '***' } })).status).toBe(400);
		expect((await call('POST', route, { state: step.state, dryRun: true, set: { 'Message-Id': 'x' } })).status).toBe(400);
		expect((await call('POST', route, { state: step.state })).status).toBe(400);
		await call('POST', '/__mock/auth', { mode: 'oidc', signInAs: { id: 'opal', name: 'Opal', roles: ['operator'] } });
		const login = await callWith({}, 'GET', '/auth/login?redirect=%2F');
		const cookie = (login.headers.get('set-cookie') ?? '').split(';')[0]!;
		const corrected = await callWith({ cookie }, 'POST', route, { state: step.state, dryRun: true, set: { amount: '70' } });
		expect(corrected.status).toBe(403);
		expect(corrected.body).toMatchObject({ code: 'forbidden', detail: expect.stringContaining('access to payloads') });
		// A replay as it was needs the role operator only.
		expect((await callWith({ cookie }, 'POST', route, { state: step.state, dryRun: true })).status).toBe(200);
	});
});

describe('slice 5: the live stream', () => {
	it('sends what ends after it opened, appended and gaps, filtered, each in the shape of the contract', async () => {
		await call('POST', '/__mock/reset');
		const { seen, type, status } = await traceEvents(
			'orders',
			'',
			async () => {
				await call('POST', '/__mock/integrations/orders/traces', { append: 1 });
				await call('POST', '/__mock/integrations/orders/traces', { gap: { reason: 'expired' } });
			},
			(events) => events.some((event) => event.event === 'trace.gap')
		);
		expect(status).toBe(200);
		expect(type).toContain('text/event-stream');
		const appended = seen.filter((event) => event.event === 'trace.appended');
		expect(appended.length).toBeGreaterThan(0);
		for (const event of appended) expect(check(event.data, 'TraceSummary')).toEqual([]);
		const gap = seen.find((event) => event.event === 'trace.gap')!;
		expect(check(gap.data, 'TraceGap')).toEqual([]);

		const failedOnly = await traceEvents(
			'orders',
			'?status=failed',
			async () => {
				await call('POST', '/__mock/integrations/orders/traces', { append: 1 });
				await call('POST', '/__mock/integrations/orders/traces', { append: 1, status: 'failed' });
			},
			(events) => events.some((event) => event.event === 'trace.appended')
		);
		const statuses = failedOnly.seen.filter((event) => event.event === 'trace.appended').map((event) => event.data.status);
		expect(statuses).toEqual(['failed']);
	});
});

describe('slice 5: runs in the sandbox', () => {
	it('runs a hermetic flow step by step, labelled a sandbox run; a body that says fail fails; a flow that reaches out is 422 not-hermetic', async () => {
		await call('POST', '/__mock/reset');
		const run = await call('POST', '/api/integrations/orders/sandbox-runs', { version: 1, flow: 'intake', headers: { 'X-Customer': 'C-1' }, body: '73' });
		expect(run.status).toBe(200);
		expect(check(run.body, 'SandboxRun')).toEqual([]);
		const result = run.body as { sandbox: boolean; status: string; steps: { step: string; headersSet?: Record<string, string> }[]; trail: string[]; output: { headers: Record<string, string> } };
		expect(result).toMatchObject({ sandbox: true, status: 'ok' });
		expect(result.steps.map((step) => step.step)).toEqual(['amount', 'make-order', 'by-amount', 'to-review']);
		expect(result.output.headers).toMatchObject({ amount: '73', 'X-Customer': 'C-1' });

		const failing = (await call('POST', '/api/integrations/orders/sandbox-runs', { version: 1, flow: 'intake', body: 'fail' })).body as { status: string; error: string };
		expect(failing).toMatchObject({ status: 'failed', error: expect.stringContaining('make-order') });

		const reaching = await call('POST', '/api/integrations/orders/sandbox-runs', { version: 1, flow: 'fulfil' });
		expect(reaching.status).toBe(422);
		expect(check(reaching.body, 'Problem')).toEqual([]);
		expect(reaching.body).toMatchObject({ code: 'not-hermetic', capabilities: [{ kind: 'fs.write', target: '/var/log/orders.log' }] });

		const noDraft = await call('POST', '/api/integrations/orders/sandbox-runs', { flow: 'intake' });
		expect(noDraft.status).toBe(404);
		expect(noDraft.body).toMatchObject({ code: 'no-draft' });
		expect((await call('POST', '/api/integrations/orders/sandbox-runs', {})).status).toBe(400);
	});
});

describe('slice 5: shares and replays proposed by the assistant', () => {
	it('a share adds a message of role share to one\'s own conversation; it needs access to payloads', async () => {
		await call('POST', '/__mock/reset');
		const { failed, step } = await failedOf();
		const id = await newSession();
		const shared = await call('POST', `/api/chat/sessions/${id}/shares`, { integration: 'orders', traceId: failed.id, state: step.state, side: 'parent' });
		expect(shared.status).toBe(201);
		expect(check(shared.body, 'ChatMessage')).toEqual([]);
		expect(shared.body).toMatchObject({
			role: 'share',
			text: 'Shared the input of orders/fulfil/ask-price',
			share: { integration: 'orders', traceId: failed.id, state: step.parent, side: 'parent', flow: 'fulfil', step: 'ask-price', message: expect.any(Object) }
		});
		const detail = (await call('GET', `/api/chat/sessions/${id}`)).body as { messages: { role: string }[] };
		expect(check(detail, 'ChatSessionDetail')).toEqual([]);
		expect(detail.messages.map((message) => message.role)).toEqual(['share']);
		const asked = await turn(id, 'what did I share');
		expect(asked.events.filter((event) => event.event === 'text.delta').map((event) => event.data.text).join('')).toContain('Shared the input of orders/fulfil/ask-price');

		const missing = await call('POST', `/api/chat/sessions/${id}/shares`, { integration: 'orders', traceId: failed.id, state: 'no-such-state' });
		expect(missing.status).toBe(404);
		const token = await makeToken({}, ['operator']);
		const byToken = await callWith({ token: token.token }, 'POST', `/api/chat/sessions/${id}/shares`, { integration: 'orders', traceId: failed.id, state: step.state });
		expect(byToken.status).toBe(403);

		// An admin without access to payloads reads the conversation: what was shared, not the message.
		const admin = await signIn('ada', 'admin', 'Ada');
		const read = (await callWith({ cookie: admin }, 'GET', `/api/chat/sessions/${id}`)).body as { messages: { role: string; share?: object }[] };
		expect(check(read, 'ChatSessionDetail')).toEqual([]);
		const shareRead = read.messages.find((message) => message.role === 'share')?.share;
		expect(shareRead).toMatchObject({ side: 'parent', state: step.parent });
		expect(shareRead).not.toHaveProperty('message');
	});

	it('"replay the failed order": a change request of kind replay with its dry run; approved, it replays', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		const proposal = await turn(id, 'replay the failed order');
		for (const event of proposal.events) expect(checkEvent(event), event.event).toEqual([]);
		const tools = proposal.events.filter((event) => event.event === 'tool.end').map((event) => (event.data.tool as { name: string }).name);
		expect(tools).toEqual(['history_search', 'trace_get', 'replay']);
		const created = proposal.events.find((event) => event.event === 'change.created')?.data.change as { id: string; payloadHash: string; replay: object; review: { dryRun: object } };
		expect(check(created, 'ChangeRequest')).toEqual([]);
		expect(created).toMatchObject({ kind: 'replay', replay: { set: { amount: '70' }, from: 'ask-price' }, review: { dryRun: { messageId: 'ORD-FAIL', flow: 'fulfil' } } });

		// A reader without access to payloads sees the names it sets, not the values.
		const viewer = await signIn('vic', 'viewer', 'Vic');
		const seen = (await callWith({ cookie: viewer }, 'GET', `/api/changes/${created.id}`)).body;
		expect(check(seen, 'ChangeRequest')).toEqual([]);
		expect(seen).toMatchObject({ replay: { set: { amount: '***' } } });
		await call('POST', '/__mock/auth', { mode: 'open' });

		const approved = await call('POST', `/api/changes/${created.id}/approve`, { payloadHash: created.payloadHash });
		expect(approved.status).toBe(200);
		expect(approved.body).toMatchObject({ status: 'executed', outcome: expect.stringContaining('Replayed ORD-FAIL: it completed') });
		const list = (await traces('orders', '?message=ORD-FAIL')).body.traces;
		expect(list.some((trace) => trace.replayed && trace.status === 'completed')).toBe(true);
	});
});

describe('slice 5, amended: approving replays, planning again, a stream that falls behind', () => {
	/** A whole turn of a conversation, as its signed-in user: the change it proposed, if any. */
	async function proposeAs(cookie: string, text: string) {
		const session = (await callWith({ cookie }, 'POST', '/api/chat/sessions')).body as { id: string };
		const stream = await callWith({ cookie }, 'POST', `/api/chat/sessions/${session.id}/messages`, { text });
		const events = String(stream.body)
			.split('\n\n')
			.map((block) => ({ event: /^event: (.+)$/m.exec(block)?.[1], data: /^data: (.+)$/m.exec(block)?.[1] }))
			.filter((event) => event.event === 'change.created' && event.data);
		return (JSON.parse(events[0]!.data!) as { change: { id: string; payloadHash: string; replay: { set?: object } } }).change;
	}

	it('approving a replay that sets headers needs access to payloads; the assistant sets none for an owner without it', async () => {
		await call('POST', '/__mock/reset');
		const withAccess = await (async () => {
			await call('POST', '/__mock/auth', { mode: 'oidc', signInAs: { id: 'pam', name: 'Pam', roles: ['approver'], payloads: true } });
			const login = await callWith({}, 'GET', '/auth/login?redirect=%2F');
			return (login.headers.get('set-cookie') ?? '').split(';')[0]!;
		})();
		const corrected = await proposeAs(withAccess, 'replay the failed order');
		expect(corrected.replay.set).toEqual({ amount: '70' });

		const without = await signIn('abe', 'approver', 'Abe');
		const refused = await callWith({ cookie: without }, 'POST', `/api/changes/${corrected.id}/approve`, { payloadHash: corrected.payloadHash });
		expect(refused.status).toBe(403);
		expect(check(refused.body, 'Problem')).toEqual([]);
		expect(refused.body).toMatchObject({ code: 'forbidden', detail: expect.stringContaining('access to payloads') });
		// Rejecting needs the role only.
		expect((await callWith({ cookie: without }, 'POST', `/api/changes/${corrected.id}/reject`, {})).status).toBe(200);

		// Abe has no access to payloads: the assistant proposes the replay as it was, which Abe may approve.
		const plain = await proposeAs(without, 'replay the failed order');
		expect(plain.replay).not.toHaveProperty('set');
		const approved = await callWith({ cookie: without }, 'POST', `/api/changes/${plain.id}/approve`, { payloadHash: plain.payloadHash });
		expect(approved.status).toBe(200);
		expect(approved.body).toMatchObject({ status: 'executed' });
	});

	it('at approval the replay is planned again: a plan other than the reviewed dry run makes it stale, and nothing is replayed', async () => {
		await call('POST', '/__mock/reset');
		const id = await newSession();
		const proposal = await turn(id, 'replay the failed order');
		const change = proposal.events.find((event) => event.event === 'change.created')?.data.change as { id: string; payloadHash: string };
		const before = (await traces('orders', '?message=ORD-FAIL')).body.traces.length;
		await call('POST', '/__mock/changes/replan-next');
		const stale = await call('POST', `/api/changes/${change.id}/approve`, { payloadHash: change.payloadHash });
		expect(stale.status).toBe(409);
		expect(check(stale.body, 'Problem')).toEqual([]);
		const read = (await call('GET', `/api/changes/${change.id}`)).body;
		expect(check(read, 'ChangeRequest')).toEqual([]);
		expect(read).toMatchObject({ status: 'stale', outcome: expect.stringContaining('planned again at approval') });
		expect((await traces('orders', '?message=ORD-FAIL')).body.traces).toHaveLength(before);
	});

	it('a stream that falls behind says so with a gap of reason behind', async () => {
		await call('POST', '/__mock/reset');
		const { seen } = await traceEvents(
			'orders',
			'',
			() => call('POST', '/__mock/integrations/orders/traces', { gap: { reason: 'behind' } }),
			(events) => events.some((event) => event.event === 'trace.gap')
		);
		const gap = seen.find((event) => event.event === 'trace.gap')!;
		expect(check(gap.data, 'TraceGap')).toEqual([]);
		expect(gap.data).toMatchObject({ reason: 'behind' });
	});
});
