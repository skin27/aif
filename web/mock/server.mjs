// A stand-in for the Factory, for development and tests of the web app.
// It implements api/openapi.yaml well enough to build against: a few
// integrations in different states (one ticks once a second), Play and Stop
// that change state after a short delay, /stats, and /api/events with a
// snapshot, deltas and pings. Node only, no dependencies.
//
//   node mock/server.mjs [--port 8080] [--host 127.0.0.1] [--static build]
//
// With --static it also serves the built app from that directory, as the
// Factory does, so the page and the API share one origin.
//
// Tests force situations through /__mock (never part of the contract):
//
//   POST   /__mock/reset                       back to the seeded fleet, stream up
//   POST   /__mock/integrations/{id}/state     {"state":"failed","reason":"..."}
//   PUT    /__mock/integrations/{id}           {"name":"...","state":"stopped"} adds one
//   DELETE /__mock/integrations/{id}           removes one
//   POST   /__mock/stream                      {"up":false} drops the stream and refuses
//                                              new ones; {"up":true} accepts them again
//   POST   /__mock/fail-next                   {"status":503,"title":"...","detail":"..."}
//                                              the next Play or Stop answers this Problem

import { createServer } from 'node:http';
import { readFile, stat } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import process from 'node:process';

const ID_PATTERN = /^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$/;
const STATES = ['stopped', 'starting', 'running', 'degraded', 'failed', 'stopping'];
const MAX_SOURCE_BYTES = 4 * 1024 * 1024;
const MINUTE = 60_000;

const CONTENT_TYPES = {
	'.html': 'text/html; charset=utf-8',
	'.js': 'text/javascript; charset=utf-8',
	'.mjs': 'text/javascript; charset=utf-8',
	'.css': 'text/css; charset=utf-8',
	'.json': 'application/json',
	'.svg': 'image/svg+xml',
	'.png': 'image/png',
	'.ico': 'image/x-icon',
	'.txt': 'text/plain; charset=utf-8',
	'.map': 'application/json'
};

/** A small seeded generator, so that every run draws the same history. */
function generator(seed) {
	let a = seed >>> 0;
	return () => {
		a = (a + 0x6d2b79f5) >>> 0;
		let t = a;
		t = Math.imul(t ^ (t >>> 15), t | 1);
		t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
		return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
	};
}

function hash(text) {
	let h = 2166136261;
	for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 16777619);
	return h >>> 0;
}

/**
 * The seeded fleet. `rate` is messages a second while running, `failShare`
 * the share of them that fail, `busy` the most messages in flight at once.
 * A `steady` one is a clock: exactly `rate`, every second.
 */
const SEED = [
	{ id: 'ticker', name: 'Ticker', state: 'running', version: 1, rate: 1, steady: true, failShare: 0, busy: 0, processed: 1_284, failed: 0 },
	{ id: 'orders', name: 'Orders intake', state: 'running', version: 7, rate: 38, failShare: 0.004, busy: 12, processed: 1_284_530, failed: 4_912 },
	{ id: 'pricing', name: 'Pricing feed', state: 'running', version: 2, rate: 0.4, failShare: 0, busy: 1, processed: 8_412, failed: 3 },
	{ id: 'invoices', name: 'Invoice export', state: 'stopped', version: 3, rate: 6, failShare: 0.01, busy: 4, processed: 48_210, failed: 127 },
	{
		id: 'ledger-sync',
		name: 'Ledger sync',
		state: 'degraded',
		reason: 'flow poll-ledger: source failed: dial tcp 10.0.4.17:5432: connect: connection refused',
		version: 12,
		rate: 3,
		failShare: 0.2,
		busy: 2,
		processed: 302_771,
		failed: 18_044
	},
	{
		id: 'edi-inbound',
		name: 'EDI inbound',
		state: 'failed',
		reason: 'runtime exited with status 1: flow parse: step edifact: unknown option "charset"',
		version: 4,
		rate: 2,
		failShare: 0,
		busy: 0,
		processed: 9_950,
		failed: 41
	}
];

/**
 * @param {{ tickMs?: number, deltaMs?: number, pingMs?: number, transitionMs?: number, staticDir?: string }} [options]
 *   How often the fleet moves, how often a delta goes out, after how much
 *   silence a ping goes out, how long Play and Stop take, and where the built
 *   app is.
 */
export function createMock(options = {}) {
	const tickMs = options.tickMs ?? 250;
	const deltaMs = options.deltaMs ?? 1000;
	const pingMs = options.pingMs ?? 15_000;
	const transitionMs = options.transitionMs ?? 700;
	const staticDir = options.staticDir ? path.resolve(options.staticDir) : undefined;

	/** @type {Map<string, any>} */
	const fleet = new Map();
	/** Ids changed since the last delta. */
	const dirty = new Set();
	/** Ids removed since the last delta. */
	const removed = new Set();
	/** Open event streams. */
	const streams = new Set();
	let streamUp = true;
	let failNext = [];
	let random = generator(1);

	const iso = (ms = Date.now()) => new Date(ms).toISOString();

	function touch(item) {
		item.updatedAt = iso();
		dirty.add(item.id);
		removed.delete(item.id);
	}

	function add(spec) {
		const now = Date.now();
		const running = spec.state === 'running' || spec.state === 'degraded' || spec.state === 'starting';
		const item = {
			id: spec.id,
			name: spec.name,
			desiredState: spec.state === 'stopped' || spec.state === 'stopping' ? 'stopped' : 'running',
			state: spec.state,
			reason: spec.reason,
			version: spec.version ?? 1,
			replicas: { desired: 0, ready: 0 },
			counters: { processed: spec.processed ?? 0, failed: spec.failed ?? 0, inFlight: 0 },
			lastProcessedAt: (spec.processed ?? 0) > 0 ? iso(now - (running ? 1000 : 3_600_000)) : undefined,
			lastFailedAt: (spec.failed ?? 0) > 0 ? iso(now - 5 * MINUTE) : undefined,
			updatedAt: iso(now),
			createdAt: iso(now - 30 * 24 * 3_600_000),
			// what follows is the mock's own, never sent
			rate: spec.rate ?? 0,
			steady: spec.steady === true,
			failShare: spec.failShare ?? 0,
			busy: spec.busy ?? 0,
			carry: 0,
			failCarry: 0,
			restarts: spec.state === 'failed' ? 3 : 0,
			startedAt: running ? iso(now - 2 * 3_600_000) : undefined,
			history: new Map(),
			timer: undefined
		};
		settleReplicas(item);
		seedHistory(item, now, spec.state);
		fleet.set(item.id, item);
		return item;
	}

	function settleReplicas(item) {
		item.replicas.desired = item.desiredState === 'running' ? 1 : 0;
		item.replicas.ready = item.state === 'running' ? 1 : 0;
		if (item.state !== 'degraded' && item.state !== 'failed') item.reason = undefined;
		if (item.state === 'stopped' || item.state === 'failed') item.counters.inFlight = 0;
	}

	/** An hour of plausible traffic before now, so that a sparkline has a shape at once. */
	function seedHistory(item, now, state) {
		const draw = generator(hash(item.id));
		const thisMinute = Math.floor(now / MINUTE) * MINUTE;
		// What stands still now stopped a while ago: its last minutes are empty.
		const quiet = state === 'stopped' ? 22 : state === 'failed' ? 9 : 0;
		// The minute the mock starts in is seeded for the part that is over, so
		// that it does not end the sparkline in a dip once it is complete.
		const elapsed = (now - thisMinute) / MINUTE;
		for (let back = 1440; back >= 0; back--) {
			const start = thisMinute - back * MINUTE;
			if (quiet > 0 && back <= quiet) continue;
			const share = back === 0 ? elapsed : 1;
			const wave = 0.75 + 0.35 * Math.sin((start / MINUTE) * 0.21 + (hash(item.id) % 7));
			const spike = draw() > 0.93 ? 1.6 + draw() : 1;
			const perMinute = item.rate * 60;
			const processed = item.steady
				? Math.round(perMinute * share)
				: Math.round(perMinute * share * wave * spike * (0.9 + draw() * 0.2));
			if (processed === 0) continue;
			item.history.set(start, {
				processed,
				failed: Math.round(processed * item.failShare * draw() * 2),
				inFlightMax: Math.round(item.busy * (0.4 + draw() * 0.6))
			});
		}
	}

	function record(item, processed, failed) {
		const start = Math.floor(Date.now() / MINUTE) * MINUTE;
		const bucket = item.history.get(start) ?? { processed: 0, failed: 0, inFlightMax: 0 };
		bucket.processed += processed;
		bucket.failed += failed;
		bucket.inFlightMax = Math.max(bucket.inFlightMax, item.counters.inFlight);
		item.history.set(start, bucket);
	}

	function reset() {
		for (const item of fleet.values()) clearTimeout(item.timer);
		for (const id of fleet.keys()) removed.add(id);
		fleet.clear();
		dirty.clear();
		random = generator(1);
		failNext = [];
		for (const spec of SEED) {
			add(spec);
			removed.delete(spec.id);
			dirty.add(spec.id);
		}
		streamUp = true;
	}

	function summary(item) {
		const out = {
			id: item.id,
			name: item.name,
			desiredState: item.desiredState,
			state: item.state,
			version: item.version,
			replicas: { ...item.replicas },
			counters: { ...item.counters },
			updatedAt: item.updatedAt
		};
		if (item.reason !== undefined) out.reason = item.reason;
		if (item.lastProcessedAt !== undefined) out.lastProcessedAt = item.lastProcessedAt;
		if (item.lastFailedAt !== undefined) out.lastFailedAt = item.lastFailedAt;
		return out;
	}

	function detail(item) {
		const answering = item.state === 'running' || item.state === 'degraded';
		const flow = {
			id: 'main',
			state: answering ? 'started' : 'unknown',
			counters: { ...item.counters }
		};
		if (answering) flow.source = item.state === 'degraded' ? 'failed' : 'running';
		if (item.lastProcessedAt !== undefined) flow.lastProcessedAt = item.lastProcessedAt;
		if (item.lastFailedAt !== undefined) flow.lastFailedAt = item.lastFailedAt;
		if (answering && item.counters.processed > 0) {
			flow.meanDurationMs = 4.2;
			flow.maxDurationMs = 61;
			flow.lastDurationMs = 3.8;
		}
		const instances = [];
		if (item.desiredState === 'running' || item.state === 'stopping') {
			const instance = {
				id: `${item.id}-0`,
				state:
					item.state === 'running' ? 'ready'
					: item.state === 'starting' ? 'starting'
					: item.state === 'failed' ? 'exited'
					: item.state === 'degraded' ? 'unready'
					: 'ready',
				restarts: item.restarts
			};
			if (item.startedAt !== undefined) instance.startedAt = item.startedAt;
			if (item.reason !== undefined) instance.reason = item.reason;
			instances.push(instance);
		}
		return { ...summary(item), flows: [flow], instances, createdAt: item.createdAt };
	}

	function sorted() {
		return [...fleet.values()].sort((a, b) => a.name.localeCompare(b.name, 'en') || (a.id < b.id ? -1 : 1));
	}

	// --- the fleet moves -----------------------------------------------------

	function tick() {
		const seconds = tickMs / 1000;
		for (const item of fleet.values()) {
			if (item.state !== 'running' && item.state !== 'degraded') continue;
			const rate = item.state === 'degraded' ? item.rate * 0.3 : item.rate;
			const breath = item.steady ? 1 : 0.6 + random() * 0.8;
			item.carry += rate * seconds * breath;
			const processed = Math.floor(item.carry);
			item.carry -= processed;
			item.failCarry += processed * item.failShare;
			const failed = Math.floor(item.failCarry);
			item.failCarry -= failed;
			const inFlight = item.busy > 0 ? Math.round(random() * item.busy) : 0;
			if (processed === 0 && failed === 0 && inFlight === item.counters.inFlight) continue;
			item.counters.processed += processed;
			item.counters.failed += failed;
			item.counters.inFlight = inFlight;
			if (processed > 0) item.lastProcessedAt = iso();
			if (failed > 0) item.lastFailedAt = iso();
			record(item, processed, failed);
			touch(item);
		}
	}

	function transition(item, state, after = transitionMs) {
		clearTimeout(item.timer);
		item.timer = setTimeout(() => {
			if (!fleet.has(item.id)) return;
			item.state = state;
			if (state === 'running') item.startedAt = iso();
			settleReplicas(item);
			touch(item);
		}, after);
	}

	function play(item) {
		if (item.desiredState === 'running') return;
		item.desiredState = 'running';
		item.state = 'starting';
		settleReplicas(item);
		touch(item);
		transition(item, 'running');
	}

	function stop(item) {
		if (item.desiredState === 'stopped') return;
		item.desiredState = 'stopped';
		const drains = item.state === 'running' || item.state === 'degraded' || item.state === 'starting';
		item.state = drains ? 'stopping' : 'stopped';
		clearTimeout(item.timer);
		settleReplicas(item);
		touch(item);
		if (drains) transition(item, 'stopped');
	}

	// --- the event stream ----------------------------------------------------

	function send(stream, event, data) {
		stream.write(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
		stream.lastWrite = Date.now();
	}

	function flush() {
		if (dirty.size === 0 && removed.size === 0) return;
		const delta = {
			at: iso(),
			changed: sorted()
				.filter((item) => dirty.has(item.id))
				.map(summary),
			removed: [...removed]
		};
		dirty.clear();
		removed.clear();
		for (const stream of streams) send(stream, 'fleet.delta', delta);
	}

	function ping() {
		const now = Date.now();
		for (const stream of streams) {
			if (now - stream.lastWrite < pingMs) continue;
			stream.write(': ping\n\n');
			stream.lastWrite = now;
		}
	}

	function openStream(request, response) {
		if (!streamUp) {
			return problem(response, 503, 'The event stream is unavailable', 'The mock was told to drop the stream.');
		}
		response.writeHead(200, {
			'Content-Type': 'text/event-stream',
			'Cache-Control': 'no-store',
			Connection: 'keep-alive',
			'X-Accel-Buffering': 'no'
		});
		streams.add(response);
		request.on('close', () => streams.delete(response));
		send(response, 'fleet.snapshot', { at: iso(), integrations: sorted().map(summary) });
	}

	function dropStreams() {
		for (const stream of streams) stream.destroy();
		streams.clear();
	}

	// --- answers -------------------------------------------------------------

	function json(response, status, body, type = 'application/json') {
		const text = JSON.stringify(body);
		response.writeHead(status, {
			'Content-Type': type,
			'Content-Length': Buffer.byteLength(text),
			'Cache-Control': 'no-store'
		});
		response.end(text);
	}

	function problem(response, status, title, detail) {
		const body = { title, status };
		if (detail !== undefined) body.detail = detail;
		json(response, status, body, 'application/problem+json');
	}

	async function readJson(request, limit = MAX_SOURCE_BYTES + 64 * 1024) {
		const chunks = [];
		let size = 0;
		for await (const chunk of request) {
			size += chunk.length;
			if (size > limit) throw Object.assign(new Error('too large'), { status: 413 });
			chunks.push(chunk);
		}
		if (size === 0) return {};
		try {
			return JSON.parse(Buffer.concat(chunks).toString('utf8'));
		} catch {
			throw Object.assign(new Error('The body is not JSON.'), { status: 400 });
		}
	}

	function deriveId(name) {
		const id = name
			.toLowerCase()
			.replace(/[^a-z0-9]+/g, '-')
			.replace(/^[^a-z]+/, '')
			.slice(0, 40)
			.replace(/-+$/, '');
		return id;
	}

	function stats(item, minutes) {
		const thisMinute = Math.floor(Date.now() / MINUTE) * MINUTE;
		const buckets = [];
		for (let back = minutes - 1; back >= 0; back--) {
			const start = thisMinute - back * MINUTE;
			const bucket = item.history.get(start);
			buckets.push({
				start: iso(start),
				processed: bucket?.processed ?? 0,
				failed: bucket?.failed ?? 0,
				inFlightMax: bucket?.inFlightMax ?? 0
			});
		}
		return { bucketSeconds: 60, buckets };
	}

	async function api(request, response, url) {
		const parts = url.pathname.split('/').filter(Boolean).slice(1).map(decodeURIComponent);
		const method = request.method ?? 'GET';
		const [resource, id, action] = parts;

		if (resource === 'health' && parts.length === 1 && method === 'GET') {
			return json(response, 200, { status: 'ok', version: 'mock' });
		}
		if (resource === 'events' && parts.length === 1 && method === 'GET') {
			return openStream(request, response);
		}
		if (resource !== 'integrations') return problem(response, 404, 'Not found', `No route for ${url.pathname}.`);

		if (parts.length === 1) {
			if (method === 'GET') return json(response, 200, { integrations: sorted().map(summary) });
			if (method === 'POST') return create(request, response);
			return problem(response, 405, 'Method not allowed');
		}

		const item = fleet.get(id);
		if (!item) return problem(response, 404, 'Integration not found', `There is no integration "${id}".`);

		if (parts.length === 2 && method === 'GET') return json(response, 200, detail(item));

		if (parts.length === 3 && (action === 'play' || action === 'stop') && method === 'POST') {
			const forced = failNext.shift();
			if (forced) return problem(response, forced.status, forced.title, forced.detail);
			if (action === 'play') play(item);
			else stop(item);
			return json(response, 202, summary(item));
		}

		if (parts.length === 3 && action === 'stats' && method === 'GET') {
			const raw = url.searchParams.get('minutes');
			const minutes = raw === null ? 60 : Number(raw);
			if (!Number.isInteger(minutes) || minutes < 1 || minutes > 1440) {
				return problem(response, 400, 'Invalid minutes', 'minutes must be a whole number from 1 to 1440.');
			}
			return json(response, 200, stats(item, minutes));
		}

		return problem(response, 404, 'Not found', `No route for ${method} ${url.pathname}.`);
	}

	async function create(request, response) {
		let body;
		try {
			body = await readJson(request);
		} catch (error) {
			if (error.status === 413) return problem(response, 413, 'The document is too large', 'A source is at most 4 MiB.');
			return problem(response, 400, 'Invalid request', error.message);
		}
		const { name, source } = body;
		if (typeof name !== 'string' || name.length < 1 || name.length > 100) {
			return problem(response, 400, 'Invalid name', 'name is required, 1 to 100 characters.');
		}
		if (typeof source !== 'string') return problem(response, 400, 'Invalid source', 'source is required.');
		if (Buffer.byteLength(source) > MAX_SOURCE_BYTES) {
			return problem(response, 413, 'The document is too large', 'A source is at most 4 MiB.');
		}
		const id = body.id ?? deriveId(name);
		if (typeof id !== 'string' || !ID_PATTERN.test(id)) {
			return problem(response, 400, 'Invalid id', 'An id is a DNS label: lowercase letters, digits and hyphens.');
		}
		if (fleet.has(id)) return problem(response, 409, 'The integration exists', `There is already an integration "${id}".`);
		const item = add({ id, name, state: 'stopped', version: 1, rate: 1 });
		item.history.clear();
		item.createdAt = iso();
		touch(item);
		return json(response, 201, detail(item));
	}

	async function hooks(request, response, url) {
		const parts = url.pathname.split('/').filter(Boolean).slice(1).map(decodeURIComponent);
		const method = request.method ?? 'GET';
		let body;
		try {
			body = await readJson(request);
		} catch (error) {
			return problem(response, 400, 'Invalid request', error.message);
		}

		if (parts[0] === 'reset' && method === 'POST') {
			reset();
			return json(response, 200, { ok: true });
		}
		if (parts[0] === 'stream' && method === 'POST') {
			streamUp = body.up !== false;
			if (!streamUp) dropStreams();
			return json(response, 200, { up: streamUp });
		}
		if (parts[0] === 'fail-next' && method === 'POST') {
			failNext.push({
				status: Number.isInteger(body.status) ? body.status : 500,
				title: typeof body.title === 'string' ? body.title : 'The mock was told to fail',
				detail: typeof body.detail === 'string' ? body.detail : undefined
			});
			return json(response, 200, { queued: failNext.length });
		}
		if (parts[0] === 'integrations' && parts[1]) {
			const id = parts[1];
			const item = fleet.get(id);
			if (parts.length === 2 && method === 'PUT') {
				if (item) return problem(response, 409, 'The integration exists');
				if (!ID_PATTERN.test(id)) return problem(response, 400, 'Invalid id');
				const state = STATES.includes(body.state) ? body.state : 'stopped';
				const created = add({ ...body, id, name: typeof body.name === 'string' ? body.name : id, state });
				touch(created);
				return json(response, 200, summary(created));
			}
			if (!item) return problem(response, 404, 'Integration not found');
			if (parts.length === 2 && method === 'DELETE') {
				clearTimeout(item.timer);
				fleet.delete(id);
				dirty.delete(id);
				removed.add(id);
				return json(response, 200, { removed: id });
			}
			if (parts.length === 3 && parts[2] === 'state' && method === 'POST') {
				if (!STATES.includes(body.state)) return problem(response, 400, 'Invalid state');
				clearTimeout(item.timer);
				item.state = body.state;
				item.desiredState = body.state === 'stopped' || body.state === 'stopping' ? 'stopped' : 'running';
				item.reason = typeof body.reason === 'string' ? body.reason.slice(0, 300) : undefined;
				if (body.state === 'failed') item.restarts += 1;
				settleReplicas(item);
				touch(item);
				return json(response, 200, summary(item));
			}
		}
		return problem(response, 404, 'Not found', `No hook for ${method} ${url.pathname}.`);
	}

	async function files(request, response, url) {
		if (!staticDir || (request.method !== 'GET' && request.method !== 'HEAD')) {
			return problem(response, 404, 'Not found', `No route for ${url.pathname}.`);
		}
		const wanted = path.join(staticDir, path.normalize(decodeURIComponent(url.pathname)));
		let file = wanted.startsWith(staticDir) ? wanted : staticDir;
		try {
			if ((await stat(file)).isDirectory()) file = path.join(file, 'index.html');
			await stat(file);
		} catch {
			// A single-page app: every unknown path is the app.
			file = path.join(staticDir, 'index.html');
		}
		try {
			const body = await readFile(file);
			response.writeHead(200, {
				'Content-Type': CONTENT_TYPES[path.extname(file)] ?? 'application/octet-stream',
				'Content-Length': body.length,
				'Cache-Control': 'no-store'
			});
			response.end(request.method === 'HEAD' ? undefined : body);
		} catch {
			problem(response, 404, 'Not found', 'The app is not built: run `npm run build`.');
		}
	}

	const server = createServer((request, response) => {
		const url = new URL(request.url ?? '/', 'http://mock');
		const route = url.pathname.startsWith('/api/') ? api : url.pathname.startsWith('/__mock/') ? hooks : files;
		route(request, response, url).catch((error) => {
			if (response.headersSent) response.destroy();
			else problem(response, 500, 'The mock failed', String(error?.message ?? error));
		});
	});

	reset();
	dirty.clear();
	removed.clear();
	const timers = [setInterval(tick, tickMs), setInterval(flush, deltaMs), setInterval(ping, Math.min(pingMs, 1000))];

	return {
		server,
		/** Starts listening; answers the address to reach it at. */
		listen(port = 0, host = '127.0.0.1') {
			return new Promise((resolve, reject) => {
				server.once('error', reject);
				server.listen(port, host, () => {
					const address = server.address();
					resolve({ port: address.port, url: `http://${host}:${address.port}` });
				});
			});
		},
		close() {
			for (const timer of timers) clearInterval(timer);
			for (const item of fleet.values()) clearTimeout(item.timer);
			dropStreams();
			server.closeAllConnections?.();
			return new Promise((resolve) => server.close(() => resolve()));
		}
	};
}

function argument(name, fallback) {
	const index = process.argv.indexOf(`--${name}`);
	return index >= 0 && process.argv[index + 1] !== undefined ? process.argv[index + 1] : fallback;
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
	const mock = createMock({ staticDir: argument('static', undefined) });
	const host = argument('host', '127.0.0.1');
	const { url } = await mock.listen(Number(argument('port', process.env.PORT ?? 8080)), host);
	console.log(`aif mock: ${url}  (api at /api, test hooks at /__mock)`);
	const shutdown = () => mock.close().then(() => process.exit(0));
	process.on('SIGINT', shutdown);
	process.on('SIGTERM', shutdown);
}
