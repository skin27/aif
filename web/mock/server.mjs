// A stand-in for the Factory, for development and tests of the web app.
// It implements api/openapi.yaml well enough to build against: a few
// integrations in different states (one ticks once a second), Play and Stop
// that change state after a short delay, /stats, and /api/events with a
// snapshot, deltas and pings. Node only, no dependencies.
//
// Slice 2: versions, a draft per integration, edits, save, discard, deploy,
// diffs, notes and the catalog, built on the recorded fixtures of
// api/fixtures. Integration `orders` is examples/orders.dil: its graph,
// catalog and canonical text are the recorded answers. The other
// integrations get a one-flow program each. An edit changes the options of
// the graph in memory and prints the step's line again (see dil.mjs); an
// option the catalog does not list is a diagnostic `unknown-option`; saving
// makes a version; a diff is a line diff of the canonical texts.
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
//   POST   /__mock/fail-next                   {"status":503,"title":"...","detail":"...",
//                                               "code":"...","field":"...","diagnostics":[...],
//                                               "route":"..."}
//                                              the next call of that route answers this
//                                              Problem: `command` (Play or Stop, the
//                                              default), `draft` (GET), `versions`,
//                                              `version`, `catalog` (an entry), `diff`,
//                                              `deploy` or `save`
//   POST   /__mock/integrations/{id}/version   {"message":"..."} saves a version as if
//                                              someone else did (a draft becomes stale)
//
// Slice 3: the assistant, conversations and change requests, with a scripted
// assistant and its own hooks: see assistant.mjs.
//
// Slice 4: instances (as pods: an id, a version, a node, restarts), scaling
// and rollouts. Each integration has a scaling class and bounds, and a number
// of instances it runs when it runs (`replicas.wanted`), kept across Stop and
// Play. The class follows the contract's rule from the deployed graph: a
// source that fires or polls by itself makes a singleton, so every timer
// integration is one, `orders` included. `pricing` receives over AS2 (an
// `as2` source, as the cluster's acceptance test does): it scales. Every
// tick moves the instances one step towards what is wanted: new ones start
// and are ready after a moment, a few at a time; extra ones go one by one; a
// deploy of a running integration rolls one instance at a time (a singleton:
// the old one first), counting `updated` and `ready`. The summary keeps the
// rollout, whatever its phase, until the next deploy. Hooks:
//
//   POST   /__mock/integrations/{id}/revert-next  {"reason":"...","afterMs":3000}
//                                              the next deploy of it never becomes
//                                              ready; after afterMs the mock deploys
//                                              the version before it again and records
//                                              the rollout `reverted` with the reason
//
// `fail-next` also takes the routes `scale` and `scaling`.
//
// Slice 6: users, roles, sessions and tokens (see access.mjs); ownership of
// conversations, who proposed and decided a change request, the sentinel and
// the MCP endpoint (see assistant.mjs). Here: every route checks the role it
// needs; notes and versions say on whose behalf (`by`); every version has
// its capabilities, and those the sandbox cannot grant (a target known only
// per message, written `${...}`) make deploy and Play answer 422
// `ungrantable`; the detail lists the deployed version's grants. Autoscaling:
// while it is on and the integration runs, every `autoscaleMs` the mock
// computes the instances needed (messages in flight divided by the target,
// rounded up, within the bounds) and steps to them, recording the step; a
// scale by a person turns it off and says who. Hooks:
//
//   POST   /__mock/integrations/{id}/load        {"inFlight":35} the messages in flight the
//                                                autoscaler sees (and the tile shows)
//   POST   /__mock/integrations/{id}/ungrantable-version  {"target":"${host}:443"} saves a
//                                                version with a capability the sandbox cannot grant
//
// Slice 5: trace mode and replay (see trace.mjs): the trace profile, the
// executions of each instance's history, their transitions and the message
// at each state (for those with access to payloads), replay with a dry run
// first, the live stream of executions, runs in the sandbox; shares of a
// payload with the assistant and replays it proposes (see assistant.mjs);
// access to payloads (see access.mjs). Hooks at /__mock/integrations/{id}/traces.

import { createHash } from 'node:crypto';
import { createServer } from 'node:http';
import { readFileSync } from 'node:fs';
import { readFile, stat } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import path from 'node:path';
import process from 'node:process';
import { createAccess, roleOf } from './access.mjs';
import { createAssistant } from './assistant.mjs';
import { createTraces } from './trace.mjs';
import {
	canonicalOf,
	changesOf,
	invalidText,
	lineDiff,
	readGraph,
	simpleProgram,
	validate
} from './dil.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const fixtures = path.resolve(here, '../../api/fixtures');
const text = (file) => readFileSync(file, 'utf8').replace(/\r\n/g, '\n');
const fixture = (name) => JSON.parse(readFileSync(path.join(fixtures, name), 'utf8'));

/** The recorded answers for examples/orders.dil. */
const ORDERS = {
	graph: fixture('factory-graph-orders.json'),
	canonical: text(path.join(fixtures, 'orders-canonical.dil')),
	// The source as written, with its comments, when the example is there.
	source: (() => {
		try {
			return text(path.resolve(here, '../../examples/orders.dil'));
		} catch {
			return text(path.join(fixtures, 'orders-canonical.dil'));
		}
	})()
};
const CATALOG = fixture('factory-catalog-orders.json');
const CATALOG_LIST = fixture('factory-catalog-list.json');
const REVISION = /^([1-9][0-9]*|draft)$/;

const ID_PATTERN = /^[a-z]([a-z0-9-]{0,38}[a-z0-9])?$/;
const STATES = ['stopped', 'starting', 'running', 'degraded', 'failed', 'stopping'];
const MAX_SOURCE_BYTES = 512 * 1024;
const ROUTES = ['command', 'draft', 'versions', 'version', 'catalog', 'diff', 'deploy', 'save', 'scale', 'scaling'];
const MINUTE = 60_000;
/** Sources that fire or poll by themselves: two instances would each do it. */
const SELF_STARTING = new Set(['timer', 'quartz', 'repeater', 'counter', 'file', 'ftp', 'ftps', 'sftp', 'smb', 'imaps', 'googledrive']);
const NODES = ['node-a', 'node-b', 'node-c'];
const MOST_REPLICAS = 100;
const LOCAL = Object.freeze({ id: 'local', name: 'local' });
/** The routes of slice 5 under an integration: trace mode, replay, runs in the sandbox. */
const TRACE_ROUTES = new Set(['tracing', 'traces', 'trace-events', 'sandbox-runs']);
const AUTOSCALE_DEFAULTS = Object.freeze({ enabled: false, targetInFlight: 10, cooldownSeconds: 60 });

/** What the sandbox cannot grant on its own terms: a target known per message, or every target. */
const ungrantableTarget = (target) => target.includes('${') || target === '*';

/** The capabilities a version declares by itself, as DIF's validation would report them. */
function declaredCapabilities(spec) {
	if (spec.program === 'orders') return [{ flow: 'fulfil', step: 'done', kind: 'fs.write', target: '/var/log/orders.log' }];
	if (spec.listener) return [{ flow: 'main', step: 'receive', kind: 'net.listen', target: ':4080' }];
	return [];
}

/** Options that name where a step connects. */
const TARGET_OPTIONS = new Set(['url', 'uri', 'host', 'endpoint']);

/**
 * The capabilities of a graph: those declared, and one `net.connect` for
 * every option that names where a step connects with a target per message
 * (`${...}`), which the sandbox cannot grant.
 */
function capabilitiesOf(declared, graph, source = '') {
	const out = [...declared];
	// The mock's stand-in for a target written per message anywhere in the
	// document (a comment will do): `${host}` in the source.
	if (source.includes('${host}')) {
		const flow = graph?.flows[0];
		out.push({ flow: flow?.id, step: flow?.steps[flow.steps.length - 1]?.id, kind: 'net.connect', target: '${host}:443' });
	}
	for (const flow of graph?.flows ?? []) {
		for (const step of flow.steps) {
			for (const [name, value] of Object.entries(step.options ?? {})) {
				if (TARGET_OPTIONS.has(name) && typeof value === 'string' && value.includes('${')) {
					out.push({ flow: flow.id, step: step.id, kind: 'net.connect', target: '${host}:443' });
				}
			}
		}
	}
	const seen = new Set();
	return out.filter((capability) => {
		const key = `${capability.kind}|${capability.target}|${capability.flow ?? ''}|${capability.step ?? ''}`;
		if (seen.has(key)) return false;
		seen.add(key);
		return true;
	});
}

/** What a deploy grants: one per kind and target, without flow and step, sorted. */
function grantsOf(capabilities) {
	const seen = new Map();
	for (const { kind, target } of capabilities) seen.set(`${kind}|${target}`, { kind, target });
	return [...seen.values()].sort((a, b) => (a.kind < b.kind ? -1 : a.kind > b.kind ? 1 : a.target < b.target ? -1 : a.target > b.target ? 1 : 0));
}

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
	{ id: 'orders', name: 'Orders intake', program: 'orders', state: 'running', version: 1, rate: 38, failShare: 0.004, busy: 12, processed: 1_284_530, failed: 4_912 },
	{ id: 'pricing', name: 'Pricing feed', structured: true, listener: 'as2', replicas: 2, state: 'running', version: 2, rate: 0.4, failShare: 0, busy: 1, processed: 8_412, failed: 3 },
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

/** How a graph scales, by the contract's rule. */
function scalingFor(graph) {
	for (const flow of graph.flows) {
		const source = flow.steps.find((step) => step.id === flow.source) ?? flow.steps.find((step) => step.kind === 'source');
		const kind = source?.function ?? source?.uri?.split(':')[0];
		if (source && SELF_STARTING.has(kind)) {
			return { class: 'singleton', reason: `flow ${flow.id}, source ${source.id} (${kind})`, minReplicas: 1, maxReplicas: 1 };
		}
	}
	return { class: 'scalable', minReplicas: 1, maxReplicas: 5 };
}

/**
 * @param {{ tickMs?: number, deltaMs?: number, pingMs?: number, transitionMs?: number, rolloutStepMs?: number, turnDelayMs?: number, autoscaleMs?: number, sentinelRunMs?: number, staticDir?: string }} [options]
 *   How often the fleet moves, how often a delta goes out, after how much
 *   silence a ping goes out, how long Play and Stop take (and an instance to
 *   start), how long a new instance of a rollout takes to be ready, the pause
 *   between the events of an assistant's turn, the least time between two
 *   steps of the autoscaler, how long a run of the sentinel takes, and where
 *   the built app is.
 */
export function createMock(options = {}) {
	const tickMs = options.tickMs ?? 250;
	const deltaMs = options.deltaMs ?? 1000;
	const pingMs = options.pingMs ?? 15_000;
	// Longer than a delta period, so that a state in between (starting,
	// stopping) always goes out in a delta before the state it ends in.
	const transitionMs = options.transitionMs ?? Math.round(deltaMs * 1.3);
	// Slow enough that each step of a rollout can be seen on the page.
	const rolloutStepMs = options.rolloutStepMs ?? 3000;
	// How often the autoscaler looks, and the least time between two of its steps.
	const autoscaleMs = options.autoscaleMs ?? 1500;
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
		const versions = versionsFor(spec, now);
		const deployed = versions.find((version) => version.number === (spec.version ?? 1)) ?? versions[versions.length - 1];
		const scaling = { ...scalingFor(deployed.graph), autoscale: { ...AUTOSCALE_DEFAULTS } };
		const item = {
			id: spec.id,
			name: spec.name,
			desiredState: spec.state === 'stopped' || spec.state === 'stopping' ? 'stopped' : 'running',
			state: spec.state,
			reason: spec.reason,
			version: spec.version ?? 1,
			replicas: { desired: 0, ready: 0 },
			scaling,
			rollout: undefined,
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
			/** How many instances it runs while running; kept across Stop and Play. */
			want: Math.min(Math.max(Number.isInteger(spec.replicas) ? spec.replicas : 1, scaling.minReplicas), scaling.maxReplicas),
			instances: [],
			/** A state a test forced (or the seed): the instances stand still until Play, Stop, a deploy or another hook. */
			forced: false,
			/** Until when the instances of a stop drain. */
			drainUntil: 0,
			/** When the next extra instance may go. */
			nextRemoveAt: 0,
			/** The next deploy never becomes ready, and is reverted: { reason, afterMs }. */
			revertNext: undefined,
			/** The deploy under way that will be reverted. */
			reverting: undefined,
			/** The messages in flight a test set (the autoscaler sees them); undefined: the seeded traffic. */
			load: undefined,
			/** When `wanted` last changed, whoever changed it: the autoscaler waits a step after it. */
			wantChangedAt: 0,
			seq: 0,
			history: new Map(),
			timer: undefined,
			versions,
			draft: undefined,
			notes: new Map()
		};
		force(item, spec.state, spec.reason, now - 2 * 3_600_000, spec.state === 'failed' ? 3 : 0);
		seedHistory(item, now, spec.state);
		fleet.set(item.id, item);
		return item;
	}

	// --- instances ---------------------------------------------------------------

	/** A new instance of `version`, ready at `readyAt` (as a pod: a name, a node). */
	function spawn(item, version, state, readyAt, startedAt = Date.now()) {
		item.seq += 1;
		const suffix = (hash(`${item.id}:${item.seq}`) % 36 ** 5).toString(36).padStart(5, '0');
		const instance = {
			id: `${item.id}-v${version}-${suffix}`,
			version,
			node: NODES[(hash(item.id) + item.seq) % NODES.length],
			state,
			startedAt: iso(startedAt),
			restarts: 0,
			reason: undefined,
			readyAt
		};
		item.instances.push(instance);
		return instance;
	}

	function readyCount(item) {
		return item.instances.filter((instance) => instance.state === 'ready').length;
	}

	/**
	 * Puts an integration in a state as a test (or the seed) says, its
	 * instances with it: that many of the deployed version, each in the
	 * state that goes with it. Such a state stands still until Play, Stop, a
	 * deploy or another hook; `running` and `stopped` move on as usual.
	 */
	function force(item, state, reason, startedAt = Date.now(), restarts = 0) {
		item.state = state;
		item.desiredState = state === 'stopped' || state === 'stopping' ? 'stopped' : 'running';
		item.reason = typeof reason === 'string' ? reason.slice(0, 300) : undefined;
		item.forced = state !== 'running' && state !== 'stopped';
		if (state === 'stopped') {
			item.instances = [];
		} else {
			item.instances = item.instances.filter((instance) => instance.version === item.version).slice(0, item.want);
			while (item.instances.length < item.want) spawn(item, item.version, 'ready', 0, startedAt);
			const instanceState = { running: 'ready', starting: 'starting', failed: 'exited', degraded: 'unready', stopping: 'unready' }[state];
			for (const instance of item.instances) {
				instance.state = instanceState;
				instance.reason = state === 'stopping' ? 'Stopping: it drains its messages.' : state === 'running' || state === 'starting' ? undefined : item.reason;
				if (state === 'failed') instance.restarts += restarts > 0 ? restarts : 1;
				if (state === 'starting') instance.readyAt = Infinity;
			}
		}
		if (state === 'stopping') item.drainUntil = Date.now() + transitionMs;
		settleReplicas(item);
	}

	/**
	 * The versions an integration starts with: `orders` has version 1 of
	 * the example; another has versions 1 to its version, each a one-flow
	 * program that ticks a little slower than the one before.
	 */
	function versionsFor(spec, now) {
		const count = spec.version ?? 1;
		const versions = [];
		for (let number = 1; number <= count; number++) {
			const createdAt = iso(now - (count - number + 1) * 24 * 3_600_000);
			const declared = declaredCapabilities(spec);
			if (spec.program === 'orders') {
				versions.push({ number, createdAt, author: 'human', by: LOCAL, declared, source: ORDERS.source, canonical: ORDERS.canonical, graph: structuredClone(ORDERS.graph) });
			} else {
				const program = simpleProgram(spec.id, spec.name ?? spec.id, 1000 * number, spec.structured === true, spec.listener);
				versions.push({
					number,
					createdAt,
					author: 'human',
					by: LOCAL,
					declared,
					source: spec.source && number === count ? spec.source : program.canonical,
					canonical: program.canonical,
					graph: program.graph
				});
			}
		}
		if (count > 1) versions[count - 1].message = 'Tick a little slower';
		return versions;
	}

	function latestOf(item) {
		return item.versions[item.versions.length - 1];
	}

	function versionOf(item, number) {
		return item.versions.find((version) => version.number === number);
	}

	function deployedOf(item) {
		return versionOf(item, item.version) ?? latestOf(item);
	}

	/** A version's capabilities, and of those the ones the sandbox cannot grant. */
	function capabilitiesOfVersion(version) {
		const capabilities = capabilitiesOf(version.declared ?? [], version.graph, version.source);
		return { capabilities, ungrantable: capabilities.filter((capability) => ungrantableTarget(capability.target)) };
	}

	/** The 422 of a deploy or Play of a version the sandbox cannot grant; undefined when it can. */
	function refuseUngrantable(response, version, what) {
		const { ungrantable } = capabilitiesOfVersion(version);
		if (ungrantable.length === 0) return false;
		const named = [...new Set(ungrantable.map((capability) => `${capability.kind} ${capability.target}`))].join(', ');
		problem(response, 422, 'The sandbox cannot grant what this version needs', `${what} needs ${named}, which the sandbox cannot grant.`, {
			code: 'ungrantable',
			capabilities: ungrantable
		});
		return true;
	}

	function settleReplicas(item) {
		item.replicas.wanted = item.want;
		item.replicas.desired = item.desiredState === 'running' ? item.want : 0;
		item.replicas.ready = readyCount(item);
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
		assistant.reset();
		access.reset();
		traces.reset();
	}

	function summary(item) {
		const out = {
			id: item.id,
			name: item.name,
			desiredState: item.desiredState,
			state: item.state,
			version: item.version,
			latestVersion: latestOf(item).number,
			hasDraft: item.draft !== undefined,
			replicas: { ...item.replicas },
			scaling: structuredClone(item.scaling),
			counters: { ...item.counters },
			updatedAt: item.updatedAt
		};
		if (item.rollout !== undefined) out.rollout = { ...item.rollout };
		if (item.reason !== undefined) out.reason = item.reason;
		if (item.lastProcessedAt !== undefined) out.lastProcessedAt = item.lastProcessedAt;
		if (item.lastFailedAt !== undefined) out.lastFailedAt = item.lastFailedAt;
		return out;
	}

	/**
	 * The share of the integration's messages a flow of it sees: an entry
	 * flow all of them, `review` (the large orders) about half.
	 */
	function shareOf(flow) {
		if (flow.entry) return 1;
		return flow.id === 'review' ? 0.5 : 1;
	}

	function detail(item) {
		const answering = item.state === 'running' || item.state === 'degraded';
		const flows = deployedOf(item)
			.graph.flows.map((node) => {
				const share = shareOf(node);
				const flow = {
					id: node.id,
					entry: node.entry,
					state: answering ? 'started' : 'unknown',
					counters: {
						processed: Math.floor(item.counters.processed * share),
						failed: node.entry ? item.counters.failed : 0,
						inFlight: Math.round(item.counters.inFlight * share)
					}
				};
				if (answering) flow.source = item.state === 'degraded' && node.entry ? 'failed' : 'running';
				if (item.lastProcessedAt !== undefined) flow.lastProcessedAt = item.lastProcessedAt;
				if (item.lastFailedAt !== undefined && node.entry) flow.lastFailedAt = item.lastFailedAt;
				if (answering && item.counters.processed > 0) {
					flow.meanDurationMs = 4.2;
					flow.maxDurationMs = 61;
					flow.lastDurationMs = 3.8;
				}
				return flow;
			})
			.sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
		const instances = item.instances.map((instance) => {
			const out = { id: instance.id, version: instance.version, node: instance.node, state: instance.state, restarts: instance.restarts };
			if (instance.startedAt !== undefined) out.startedAt = instance.startedAt;
			if (instance.reason !== undefined) out.reason = instance.reason;
			return out;
		});
		const grants = grantsOf(capabilitiesOfVersion(deployedOf(item)).capabilities);
		return { ...summary(item), flows, instances, createdAt: item.createdAt, grants, sandboxed: true, tracing: traces.tracingOf(item) };
	}

	function sorted() {
		return [...fleet.values()].sort((a, b) => a.name.localeCompare(b.name, 'en') || (a.id < b.id ? -1 : 1));
	}

	// --- the fleet moves -----------------------------------------------------

	function tick() {
		const seconds = tickMs / 1000;
		const now = Date.now();
		for (const item of fleet.values()) reconcile(item, now);
		for (const item of fleet.values()) {
			if (item.state !== 'running' && item.state !== 'degraded') continue;
			// Every ready instance takes its share of the work.
			const rate = item.state === 'degraded' ? item.rate * 0.3 : item.rate * Math.max(1, readyCount(item));
			const breath = item.steady ? 1 : 0.6 + random() * 0.8;
			item.carry += rate * seconds * breath;
			const processed = Math.floor(item.carry);
			item.carry -= processed;
			item.failCarry += processed * item.failShare;
			const failed = Math.floor(item.failCarry);
			item.failCarry -= failed;
			// A load a test set is what is in flight, give or take; else the seeded traffic.
			const inFlight = item.load !== undefined ? item.load : item.busy > 0 ? Math.round(random() * item.busy) : 0;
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

	/**
	 * Moves the instances of an integration one step towards what is wanted,
	 * and the state with them. A forced state stands still.
	 */
	function reconcile(item, now) {
		if (item.forced) return;
		const before = JSON.stringify([item.state, item.reason, item.version, item.rollout, item.instances]);

		if (item.desiredState === 'stopped') {
			if (item.instances.length > 0 && now >= item.drainUntil) item.instances = [];
			item.state = item.instances.length > 0 ? 'stopping' : 'stopped';
			if (item.rollout?.phase === 'progressing') countRollout(item);
		} else {
			const roll = item.rollout?.phase === 'progressing' ? item.rollout : undefined;
			if (roll && item.reverting && now >= Date.parse(roll.startedAt) + item.reverting.afterMs) revert(item, now);
			const rolling = item.rollout?.phase === 'progressing' ? item.rollout : undefined;

			// Instances that are done starting are ready; one that cannot start exits, and is started again.
			for (const instance of item.instances) {
				if (now < instance.readyAt) continue;
				if (instance.state === 'starting' && instance.doomed) {
					instance.state = 'exited';
					instance.restarts += 1;
					instance.reason = item.reverting?.reason ?? 'runtime exited with status 1';
					instance.readyAt = now + Math.max(tickMs, (item.reverting?.afterMs ?? transitionMs) / 4);
				} else if (instance.state === 'exited' && instance.doomed) {
					instance.state = 'starting';
					instance.readyAt = now + Math.max(tickMs, (item.reverting?.afterMs ?? transitionMs) / 4);
				} else if (instance.state === 'starting') {
					instance.state = 'ready';
					instance.reason = undefined;
				}
			}

			if (rolling) {
				const fresh = item.instances.filter((instance) => instance.version === rolling.toVersion);
				const old = item.instances.filter((instance) => instance.version !== rolling.toVersion);
				const freshReady = fresh.filter((instance) => instance.state === 'ready').length;
				if (item.scaling.class === 'singleton') {
					// The old one stops before the new one starts.
					item.instances = fresh;
					if (fresh.length === 0) spawn(item, rolling.toVersion, 'starting', now + rolloutStepMs).doomed = Boolean(item.reverting);
				} else {
					// One at a time, never fewer ready than wanted: an old one goes once a new one is ready.
					const keepOld = Math.max(0, item.want - freshReady);
					const going = new Set(old.slice(0, Math.max(0, old.length - keepOld)));
					item.instances = item.instances.filter((instance) => !going.has(instance));
					const startingFresh = fresh.filter((instance) => instance.state !== 'ready').length;
					if (startingFresh === 0 && freshReady < item.want) {
						spawn(item, rolling.toVersion, 'starting', now + rolloutStepMs).doomed = Boolean(item.reverting);
					}
				}
				const left = item.instances.filter((instance) => instance.version !== rolling.toVersion).length;
				if (freshReady >= item.want && left === 0) {
					// Complete: it stays in the summary, ended, until the next deploy.
					item.instances = item.instances.slice(0, item.want);
					item.rollout = { ...rolling, phase: 'complete', endedAt: iso(now) };
				}
				countRollout(item);
			} else if (item.instances.length < item.want) {
				// A few at once, each ready a moment after the one before.
				const missing = item.want - item.instances.length;
				for (let index = 0; index < missing; index++) spawn(item, item.version, 'starting', now + transitionMs * (1 + index * 0.5));
			} else if (item.instances.length > item.want && now >= item.nextRemoveAt) {
				// Extra ones go one by one, the newest first.
				const newest = [...item.instances].sort((a, b) => (a.startedAt < b.startedAt ? 1 : -1))[0];
				item.instances = item.instances.filter((instance) => instance !== newest);
				item.nextRemoveAt = now + transitionMs / 2;
			}

			// Running once one is ready and none has failed: while it scales up or
			// rolls out, fewer than desired can be ready.
			const ready = readyCount(item);
			const exited = item.instances.find((instance) => instance.state === 'exited');
			if (exited) {
				item.state = 'failed';
				item.reason = exited.reason;
			} else item.state = ready > 0 ? 'running' : 'starting';
		}

		settleReplicas(item);
		if (JSON.stringify([item.state, item.reason, item.version, item.rollout, item.instances]) !== before) touch(item);
	}

	/** How many instances run the rollout's version (`updated`), and how many of those are ready. */
	function countRollout(item) {
		if (!item.rollout) return;
		const fresh = item.instances.filter((instance) => instance.version === item.rollout.toVersion);
		item.rollout.updated = fresh.length;
		item.rollout.ready = fresh.filter((instance) => instance.state === 'ready').length;
	}

	/** The deploy under way did not become ready in time: the version before it is deployed again. */
	function revert(item, now) {
		const roll = item.rollout;
		item.instances = item.instances.filter((instance) => instance.version !== roll.toVersion);
		item.version = roll.fromVersion ?? item.version;
		item.rollout = {
			...roll,
			phase: roll.fromVersion === undefined ? 'failed' : 'reverted',
			reason: item.reverting.reason,
			updated: 0,
			ready: 0,
			endedAt: iso(now)
		};
		item.reverting = undefined;
	}

	function play(item) {
		if (item.desiredState === 'running') return;
		item.desiredState = 'running';
		item.forced = false;
		item.state = 'starting';
		const now = Date.now();
		item.instances = [];
		for (let index = 0; index < item.want; index++) spawn(item, item.version, 'starting', now + transitionMs);
		settleReplicas(item);
		touch(item);
	}

	function stop(item) {
		if (item.desiredState === 'stopped') return;
		item.desiredState = 'stopped';
		item.forced = false;
		// The rollout stays until the next deploy; one under way goes on at the
		// next Play, which starts the deployed version only. A revert armed is off.
		item.reverting = undefined;
		const drains = item.instances.length > 0 && item.state !== 'failed';
		item.state = drains ? 'stopping' : 'stopped';
		if (drains) {
			item.drainUntil = Date.now() + transitionMs;
			for (const instance of item.instances) {
				instance.state = 'unready';
				instance.reason = 'Stopping: it drains its messages.';
			}
		} else {
			item.instances = [];
		}
		settleReplicas(item);
		touch(item);
	}

	/**
	 * Sets how many instances run. Answers a Problem's fields when it is
	 * refused, as the contract says: 409 `singleton`, 400 `out-of-bounds`.
	 */
	function scale(item, replicas, by = LOCAL) {
		if (!Number.isInteger(replicas) || replicas < 1 || replicas > MOST_REPLICAS) {
			return { status: 400, title: 'Invalid replicas', detail: `replicas is a whole number from 1 to ${MOST_REPLICAS}.`, field: 'replicas' };
		}
		if (item.scaling.class === 'singleton' && replicas > 1) {
			return {
				status: 409,
				title: 'The integration is a singleton',
				detail: `${item.name} runs one instance only: ${item.scaling.reason}.`,
				code: 'singleton',
				field: 'replicas'
			};
		}
		if (replicas < item.scaling.minReplicas || replicas > item.scaling.maxReplicas) {
			return {
				status: 400,
				title: 'Out of bounds',
				detail: `${replicas} is outside the bounds of ${item.name}: ${item.scaling.minReplicas} to ${item.scaling.maxReplicas}.`,
				code: 'out-of-bounds',
				field: 'replicas'
			};
		}
		// A person scales while autoscaling is on: it goes off, also for the
		// number it has, so that the number stays; and says who.
		if (item.scaling.autoscale.enabled) {
			const { disabled: _gone, ...settings } = item.scaling.autoscale;
			item.scaling.autoscale = { ...settings, enabled: false, disabled: { at: iso(), cause: 'scale', by: { id: by.id, name: by.name } } };
			touch(item);
		}
		if (replicas === item.want) return undefined;
		item.want = replicas;
		item.wantChangedAt = Date.now();
		item.nextRemoveAt = Date.now();
		settleReplicas(item);
		touch(item);
		return undefined;
	}

	/** What is wrong with autoscale settings, as a Problem's fields; undefined when they are fine. */
	function autoscaleRefusal(autoscale) {
		if (typeof autoscale !== 'object' || autoscale === null || Array.isArray(autoscale)) {
			return { status: 400, title: 'Invalid autoscale', detail: 'autoscale is an object.', field: 'autoscale' };
		}
		if (typeof autoscale.enabled !== 'boolean') {
			return { status: 400, title: 'Invalid autoscale', detail: 'autoscale.enabled is true or false.', field: 'autoscale.enabled' };
		}
		const { targetInFlight: target, cooldownSeconds: cooldown } = autoscale;
		if (!Number.isInteger(target) || target < 1 || target > 10_000) {
			return { status: 400, title: 'Invalid autoscale', detail: 'autoscale.targetInFlight is a whole number from 1 to 10000.', field: 'autoscale.targetInFlight' };
		}
		if (!Number.isInteger(cooldown) || cooldown < 30 || cooldown > 3600) {
			return { status: 400, title: 'Invalid autoscale', detail: 'autoscale.cooldownSeconds is a whole number from 30 to 3600.', field: 'autoscale.cooldownSeconds' };
		}
		return undefined;
	}

	/**
	 * One look of the autoscaler at every integration whose autoscaling is on
	 * and that runs without a rollout under way: the instances needed are the
	 * messages in flight divided by the target, rounded up, within the bounds.
	 * It steps to them, at most once per `autoscaleMs` after the last change
	 * of `wanted`, whoever made it.
	 */
	function autoscaleTick() {
		const now = Date.now();
		for (const item of fleet.values()) {
			const autoscale = item.scaling.autoscale;
			if (!autoscale.enabled || item.scaling.class !== 'scalable' || item.state !== 'running') continue;
			if (item.rollout?.phase === 'progressing' || now - item.wantChangedAt < autoscaleMs) continue;
			const inFlight = item.load ?? item.busy;
			const needed = Math.min(Math.max(Math.ceil(inFlight / autoscale.targetInFlight), item.scaling.minReplicas, 1), item.scaling.maxReplicas);
			if (needed === item.want) continue;
			const ready = readyCount(item);
			item.scaling.lastAutoscale = {
				at: iso(now),
				from: item.want,
				to: needed,
				reason: `in flight ${inFlight} over ${ready} ready ${ready === 1 ? 'instance' : 'instances'}, target ${autoscale.targetInFlight}`
			};
			item.want = needed;
			item.wantChangedAt = now;
			item.nextRemoveAt = now;
			settleReplicas(item);
			touch(item);
		}
	}

	/** Sets the bounds, and autoscaling when given; the instances wanted are brought within the bounds. */
	function setScaling(item, minReplicas, maxReplicas, autoscale) {
		const whole = (value) => Number.isInteger(value) && value >= 1 && value <= MOST_REPLICAS;
		if (!whole(minReplicas) || !whole(maxReplicas)) {
			return {
				status: 400,
				title: 'Invalid bounds',
				detail: `minReplicas and maxReplicas are whole numbers from 1 to ${MOST_REPLICAS}.`,
				field: whole(minReplicas) ? 'maxReplicas' : 'minReplicas'
			};
		}
		if (minReplicas > maxReplicas) {
			return {
				status: 400,
				title: 'Invalid bounds',
				detail: `minReplicas ${minReplicas} is more than maxReplicas ${maxReplicas}.`,
				field: 'maxReplicas'
			};
		}
		if (item.scaling.class === 'singleton' && maxReplicas > 1) {
			return {
				status: 409,
				title: 'The integration is a singleton',
				detail: `${item.name} runs one instance only: ${item.scaling.reason}.`,
				code: 'singleton',
				field: 'maxReplicas'
			};
		}
		if (autoscale !== undefined) {
			const refused = autoscaleRefusal(autoscale);
			if (refused) return refused;
			if (autoscale.enabled && item.scaling.class === 'singleton') {
				return {
					status: 409,
					title: 'The integration is a singleton',
					detail: `${item.name} cannot autoscale: it runs one instance only (${item.scaling.reason}).`,
					code: 'singleton',
					field: 'autoscale.enabled'
				};
			}
		}
		item.scaling = { ...item.scaling, minReplicas, maxReplicas };
		// All of it, when given; a PUT that sets it clears why the Factory turned it off.
		if (autoscale !== undefined) {
			item.scaling.autoscale = { enabled: autoscale.enabled, targetInFlight: autoscale.targetInFlight, cooldownSeconds: autoscale.cooldownSeconds };
		}
		const want = Math.min(Math.max(item.want, minReplicas), maxReplicas);
		if (want !== item.want) item.wantChangedAt = Date.now();
		item.want = want;
		item.nextRemoveAt = Date.now();
		settleReplicas(item);
		touch(item);
		return undefined;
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

	/** An event `ping` every `pingMs`, whatever else is sent. */
	function ping() {
		const now = Date.now();
		for (const stream of streams) {
			if (now - stream.lastPing < pingMs) continue;
			stream.lastPing = now;
			send(stream, 'ping', { at: iso(now) });
		}
	}

	function openStream(request, response, identity) {
		if (!streamUp) {
			return problem(response, 503, 'The event stream is unavailable', 'The mock was told to drop the stream.');
		}
		// The stream is the user's who opened it: it closes when their session ends or their token goes.
		response.identity = identity;
		response.writeHead(200, {
			'Content-Type': 'text/event-stream',
			'Cache-Control': 'no-store',
			Connection: 'keep-alive',
			'X-Accel-Buffering': 'no'
		});
		streams.add(response);
		response.lastPing = Date.now();
		request.on('close', () => streams.delete(response));
		send(response, 'fleet.snapshot', { at: iso(), integrations: sorted().map(summary) });
	}

	/** Sends an event to every open stream of /api/events, or to those whose user `to` lets read it. */
	function broadcast(event, data, to = () => true) {
		// `data` may be a function of the stream's user: what that user may see.
		for (const stream of streams) if (to(stream.identity)) send(stream, event, typeof data === 'function' ? data(stream.identity) : data);
	}

	/** Closes the streams whose user matches: a session that ended, a token deleted. */
	function closeStreams(match) {
		for (const stream of [...streams]) {
			if (!match(stream.identity)) continue;
			streams.delete(stream);
			stream.end();
		}
		traces.closeStreams(match);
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

	function problem(response, status, title, detail, extra = {}) {
		const body = { title, status };
		if (detail !== undefined) body.detail = detail;
		Object.assign(body, extra);
		json(response, status, body, 'application/problem+json');
	}

	/** Answers the failure a test queued for this route, if any; true when it did. */
	function forced(response, route) {
		const index = failNext.findIndex((failure) => failure.route === route);
		if (index < 0) return false;
		const [failure] = failNext.splice(index, 1);
		const extra = {};
		if (failure.code) extra.code = failure.code;
		if (failure.field) extra.field = failure.field;
		if (failure.diagnostics) extra.diagnostics = failure.diagnostics;
		problem(response, failure.status, failure.title, failure.detail, extra);
		return true;
	}

	// A JSON-escaped document of 512 KiB fits; the size rule is checked on the decoded source.
	async function readJson(request, limit = 6 * MAX_SOURCE_BYTES + 64 * 1024) {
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

	function stats(item, minutes, flowId) {
		const thisMinute = Math.floor(Date.now() / MINUTE) * MINUTE;
		// A flow sees its share of the messages; a flow no runtime reported, none.
		const flow = flowId === null ? undefined : deployedOf(item).graph.flows.find((node) => node.id === flowId);
		const share = flowId === null ? 1 : flow ? shareOf(flow) : 0;
		const failShare = flowId === null || flow?.entry ? 1 : 0;
		const buckets = [];
		for (let back = minutes - 1; back >= 0; back--) {
			const start = thisMinute - back * MINUTE;
			const bucket = item.history.get(start);
			buckets.push({
				start: iso(start),
				processed: Math.floor((bucket?.processed ?? 0) * share),
				failed: Math.floor((bucket?.failed ?? 0) * failShare),
				inFlightMax: Math.round((bucket?.inFlightMax ?? 0) * share)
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
		if (resource === 'session' && parts.length === 1 && method === 'GET') {
			return json(response, 200, access.sessionInfo(request));
		}
		// Credentials first, then the role the route needs; the routes check ownership.
		const identity = access.guard(request, response, roleOf(method, parts));
		if (!identity) return;
		request.identity = identity;

		if (resource === 'tokens') return access.tokenRoute(request, response, url, parts, method, identity, readJson);
		if (resource === 'events' && parts.length === 1 && method === 'GET') {
			return openStream(request, response, identity);
		}
		if (resource === 'catalog' && method === 'GET') {
			if (parts.length === 1) return json(response, 200, CATALOG_LIST);
			if (forced(response, 'catalog')) return;
			const entry = parts.length === 2 ? CATALOG[parts[1]] : undefined;
			if (!entry) return problem(response, 404, 'No such step', `The catalog has no step "${parts[1]}".`);
			return json(response, 200, entry);
		}
		if (resource === 'assistant' || resource === 'chat' || resource === 'changes' || resource === 'sentinel') {
			return assistant.route(request, response, url, parts, method);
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
			if (forced(response, 'command')) return;
			if (action === 'play' && item.desiredState !== 'running' && refuseUngrantable(response, deployedOf(item), `Version ${item.version}`)) return;
			if (action === 'play') play(item);
			else stop(item);
			return json(response, 202, summary(item));
		}

		if (parts.length === 3 && (action === 'scale' || action === 'scaling')) {
			const wanted = action === 'scale' ? 'POST' : 'PUT';
			if (method !== wanted) return problem(response, 405, 'Method not allowed');
			let body;
			try {
				body = await readJson(request);
			} catch (error) {
				return problem(response, 400, 'Invalid request', error.message);
			}
			if (typeof body !== 'object' || body === null || Array.isArray(body)) {
				return problem(response, 400, 'Invalid request', 'The body is not an object.');
			}
			if (forced(response, action)) return;
			const refused =
				action === 'scale'
					? scale(item, body.replicas, identity.user)
					: setScaling(item, body.minReplicas, body.maxReplicas, body.autoscale);
			if (refused) {
				const { status, title, detail, ...extra } = refused;
				return problem(response, status, title, detail, extra);
			}
			return json(response, action === 'scale' ? 202 : 200, summary(item));
		}

		if (parts.length === 3 && action === 'stats' && method === 'GET') {
			const raw = url.searchParams.get('minutes');
			const minutes = raw === null ? 60 : Number(raw);
			if (!Number.isInteger(minutes) || minutes < 1 || minutes > 1440) {
				return problem(response, 400, 'Invalid minutes', 'minutes must be a whole number from 1 to 1440.');
			}
			return json(response, 200, stats(item, minutes, url.searchParams.get('flow')));
		}

		if (parts.length >= 3 && TRACE_ROUTES.has(action)) return traces.route(request, response, url, item, parts.slice(2), method);

		return design(request, response, url, item, parts.slice(2), method);
	}

	// --- slice 2: versions, the draft, deploy, diff, notes -------------------

	function invalid(response, status, title, detail, diagnostics) {
		const body = { title, status, code: 'invalid-document' };
		if (detail !== undefined) body.detail = detail;
		if (diagnostics) body.diagnostics = diagnostics.slice(0, 200);
		json(response, status, body, 'application/problem+json');
	}

	function sha256(text) {
		return createHash('sha256').update(text).digest('hex');
	}

	function versionSummary(item, version) {
		const out = {
			number: version.number,
			createdAt: version.createdAt,
			author: version.author,
			by: { ...(version.by ?? LOCAL) },
			flowCount: version.graph.flows.length,
			sha256: sha256(version.source),
			deployed: version.number === item.version
		};
		if (version.message) out.message = version.message;
		return out;
	}

	function versionDetail(item, version) {
		return {
			...versionSummary(item, version),
			source: version.source,
			canonical: version.canonical,
			graph: version.graph,
			...capabilitiesOfVersion(version)
		};
	}

	function draftOut(item) {
		const draft = item.draft;
		const out = { baseVersion: draft.baseVersion, source: draft.source, validation: draft.validation, updatedAt: draft.updatedAt };
		const base = versionOf(item, draft.baseVersion);
		if (draft.graph) {
			out.graph = draft.graph;
			if (base) out.changes = changesOf(base.graph, draft.graph);
		}
		// A valid draft lists its capabilities, as its version would.
		if (draft.validation?.valid && draft.graph) {
			Object.assign(out, capabilitiesOfVersion({ declared: base?.declared ?? [], graph: draft.graph, source: draft.source }));
		}
		return out;
	}

	/** Validates the draft again and marks it changed. */
	function settleDraft(item) {
		const draft = item.draft;
		draft.updatedAt = iso();
		draft.validation = draft.graph ? validate(draft.graph, draft.source, CATALOG, draft.updatedAt) : draft.validation;
		touch(item);
	}

	/** A draft made from a version: the same text, graph and canonical form. */
	function draftFrom(version) {
		return {
			baseVersion: version.number,
			source: version.canonical,
			canonical: version.canonical,
			graph: structuredClone(version.graph),
			validation: { valid: true, diagnostics: [], checkedAt: iso() },
			updatedAt: iso()
		};
	}

	function isScalar(value) {
		return typeof value === 'string' || typeof value === 'boolean' || (typeof value === 'number' && Number.isFinite(value));
	}

	/** The canonical text and graph of a revision, or undefined. */
	function revision(item, name) {
		if (name === 'draft') return item.draft ? { canonical: item.draft.canonical, graph: item.draft.graph } : undefined;
		return versionOf(item, Number(name));
	}

	function deploy(item, number) {
		if (item.version === number) return;
		const from = item.version;
		item.version = number;
		item.reverting = undefined;
		if (item.desiredState === 'running') {
			// Rolled out by the reconciler: a singleton's old instance first goes,
			// a scalable one's are replaced one at a time.
			item.forced = false;
			item.reason = undefined;
			item.rollout = { fromVersion: from, toVersion: number, phase: 'progressing', updated: 0, ready: 0, startedAt: iso() };
			if (item.revertNext) {
				item.reverting = item.revertNext;
				item.revertNext = undefined;
			}
			reconcile(item, Date.now());
		}
		// Stopped, only the deployed version changes: no rollout of its own, and
		// the summary keeps the last one, as the contract says.
		settleReplicas(item);
		touch(item);
	}

	async function design(request, response, url, item, rest, method) {
		const [what, sub] = rest;
		let body = {};
		if (method === 'POST' || method === 'PUT') {
			try {
				body = await readJson(request);
			} catch (error) {
				if (error.status === 413) return problem(response, 413, 'The document is too large', 'A source is at most 512 KiB.');
				return problem(response, 400, 'Invalid request', error.message);
			}
			if (typeof body !== 'object' || body === null || Array.isArray(body)) {
				return problem(response, 400, 'Invalid request', 'The body is not an object.');
			}
		}

		if (what === 'versions' && method === 'GET') {
			if (forced(response, rest.length === 1 ? 'versions' : 'version')) return;
			if (rest.length === 1) {
				return json(response, 200, { versions: [...item.versions].reverse().map((version) => versionSummary(item, version)) });
			}
			const number = Number(sub);
			const version = rest.length === 2 && Number.isInteger(number) ? versionOf(item, number) : undefined;
			if (!version) return problem(response, 404, 'Version not found', `Integration "${item.id}" has no version ${sub}.`);
			return json(response, 200, versionDetail(item, version));
		}

		if (what === 'draft' && rest.length === 1) {
			if (method === 'GET') {
				if (forced(response, 'draft')) return;
				if (!item.draft) return problem(response, 404, 'No draft', `Integration "${item.id}" has no draft.`, { code: 'no-draft' });
				return json(response, 200, draftOut(item));
			}
			if (method === 'DELETE') {
				if (item.draft) {
					item.draft = undefined;
					touch(item);
				}
				response.writeHead(204, { 'Cache-Control': 'no-store' });
				return response.end();
			}
			if (method === 'PUT') {
				if (typeof body.source !== 'string') return problem(response, 400, 'Invalid source', 'source is required.');
				if (Buffer.byteLength(body.source) > MAX_SOURCE_BYTES) {
					return problem(response, 413, 'The document is too large', 'A source is at most 512 KiB.');
				}
				const baseNumber = item.draft?.baseVersion ?? body.baseVersion ?? latestOf(item).number;
				const base = versionOf(item, baseNumber);
				if (!base) return problem(response, 404, 'Version not found', `There is no version ${baseNumber}.`);
				const read = readGraph(body.source, base.graph);
				const at = iso();
				const removed = read.graph ? changesOf(base.graph, read.graph) : undefined;
				const somethingGone = removed && (removed.flowsRemoved.length > 0 || removed.steps.some((step) => step.change === 'removed'));
				item.draft = {
					baseVersion: base.number,
					source: body.source,
					// The mock prints no structure: a text with a step or flow less is its own canonical form.
					canonical: read.graph && !somethingGone ? canonicalOf(read.graph, base.canonical) : body.source,
					graph: read.graph,
					validation: read.graph ? undefined : invalidText(read.problem, at),
					updatedAt: at
				};
				settleDraft(item);
				return json(response, 200, draftOut(item));
			}
		}

		if (what === 'draft' && sub === 'edits' && rest.length === 2 && method === 'POST') {
			const edits = body.edits;
			if (!Array.isArray(edits) || edits.length < 1 || edits.length > 100) {
				return problem(response, 400, 'Invalid edits', 'edits is a list of 1 to 100 edits.');
			}
			for (const edit of edits) {
				const named = edit && typeof edit.flow === 'string' && typeof edit.step === 'string' && typeof edit.option === 'string';
				const fine = named && (edit.op === 'removeOption' || (edit.op === 'setOption' && isScalar(edit.value)));
				if (!fine) return problem(response, 400, 'Invalid edit', 'An edit is setOption (flow, step, option, value) or removeOption (flow, step, option).');
			}
			let draft = item.draft;
			if (!draft) {
				const base = versionOf(item, body.baseVersion ?? latestOf(item).number);
				if (!base) return problem(response, 404, 'Version not found', `There is no version ${body.baseVersion}.`);
				draft = draftFrom(base);
			}
			if (!draft.graph) {
				return problem(response, 409, 'The draft does not parse', 'Fix its source first, or discard it.');
			}
			const graph = structuredClone(draft.graph);
			for (const edit of edits) {
				const step = graph.flows.find((flow) => flow.id === edit.flow)?.steps.find((candidate) => candidate.id === edit.step);
				if (!step) {
					return problem(response, 422, 'No such step', `The draft has no step "${edit.step}" in flow "${edit.flow}".`);
				}
				if (edit.op === 'setOption') step.options[edit.option] = edit.value;
				else delete step.options[edit.option];
			}
			const canonical = canonicalOf(graph, draft.canonical);
			item.draft = { ...draft, graph, canonical, source: canonical };
			settleDraft(item);
			return json(response, 200, draftOut(item));
		}

		if (what === 'draft' && sub === 'save' && rest.length === 2 && method === 'POST') {
			if (forced(response, 'save')) return;
			const draft = item.draft;
			if (!draft) return problem(response, 404, 'No draft', `Integration "${item.id}" has no draft.`, { code: 'no-draft' });
			if (body.message !== undefined && (typeof body.message !== 'string' || body.message.length > 500)) {
				return problem(response, 400, 'Invalid message', 'message is text of at most 500 characters.');
			}
			const latest = latestOf(item);
			if (draft.baseVersion !== latest.number) {
				return problem(
					response,
					409,
					'The draft is not based on the latest version',
					`It was made from version ${draft.baseVersion}; version ${latest.number} was saved since.`,
					{ code: 'stale-base' }
				);
			}
			if (draft.canonical === latest.canonical) {
				return problem(response, 409, 'The draft does not differ from its base version', 'There is nothing to save.', {
					code: 'no-change'
				});
			}
			const validation = draft.graph ? validate(draft.graph, draft.source, CATALOG, iso()) : draft.validation;
			if (!validation.valid) {
				return invalid(response, 422, 'The draft does not pass validation', undefined, validation.diagnostics);
			}
			const base = versionOf(item, draft.baseVersion);
			const by = request.identity?.user ?? LOCAL;
			const version = {
				number: latest.number + 1,
				createdAt: iso(),
				author: 'human',
				by: { id: by.id, name: by.name },
				declared: base?.declared ?? [],
				source: draft.source,
				canonical: draft.canonical,
				graph: draft.graph
			};
			if (body.message) version.message = body.message;
			item.versions.push(version);
			item.draft = undefined;
			touch(item);
			return json(response, 201, versionDetail(item, version));
		}

		if (what === 'deploy' && rest.length === 1 && method === 'POST') {
			if (forced(response, 'deploy')) return;
			const number = body.version;
			if (!Number.isInteger(number) || number < 1) return problem(response, 400, 'Invalid version', 'version is a whole number from 1.');
			if (!versionOf(item, number)) return problem(response, 404, 'Version not found', `There is no version ${number}.`);
			if (item.version !== number && refuseUngrantable(response, versionOf(item, number), `Version ${number}`)) return;
			deploy(item, number);
			return json(response, 202, summary(item));
		}

		if (what === 'diff' && rest.length === 1 && method === 'GET') {
			if (forced(response, 'diff')) return;
			const from = url.searchParams.get('from');
			const to = url.searchParams.get('to');
			if (!from || !to || !REVISION.test(from) || !REVISION.test(to)) {
				return problem(response, 400, 'Invalid revisions', 'from and to are each a version number or "draft".');
			}
			const a = revision(item, from);
			const b = revision(item, to);
			if (!a || !b) return problem(response, 404, 'Revision not found', `There is no revision ${!a ? from : to}.`);
			const diff = { from, to, ...lineDiff(a.canonical, b.canonical) };
			if (a.graph && b.graph) diff.changes = changesOf(a.graph, b.graph);
			return json(response, 200, diff);
		}

		if (what === 'notes' && rest.length === 1) {
			const keyOf = (target) => (target.flow ? (target.step ? `${target.flow}/${target.step}` : target.flow) : '');
			if (method === 'GET') {
				const notes = [...item.notes.entries()].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)).map(([, note]) => note);
				return json(response, 200, { notes });
			}
			if (method === 'PUT') {
				const target = body.target;
				const ok =
					typeof target === 'object' &&
					target !== null &&
					(target.flow === undefined || typeof target.flow === 'string') &&
					(target.step === undefined || (typeof target.step === 'string' && typeof target.flow === 'string'));
				if (!ok) return problem(response, 400, 'Invalid target', 'A target is {}, {flow} or {flow, step}.');
				if (typeof body.markdown !== 'string' || body.markdown.length < 1 || body.markdown.length > 65536) {
					return problem(response, 400, 'Invalid note', 'markdown is 1 to 65536 characters.');
				}
				const clean = {};
				if (target.flow) clean.flow = target.flow;
				if (target.flow && target.step) clean.step = target.step;
				const note = { target: clean, markdown: body.markdown, author: 'human', by: request.identity?.user?.name ?? 'local', updatedAt: iso() };
				item.notes.set(keyOf(clean), note);
				return json(response, 200, note);
			}
			if (method === 'DELETE') {
				const flow = url.searchParams.get('flow') ?? undefined;
				const step = url.searchParams.get('step') ?? undefined;
				if (step && !flow) return problem(response, 400, 'Invalid target', 'step needs flow.');
				item.notes.delete(keyOf({ flow, step }));
				response.writeHead(204, { 'Cache-Control': 'no-store' });
				return response.end();
			}
		}

		return problem(response, 404, 'Not found', `No route for ${method} ${url.pathname}.`);
	}

	async function create(request, response) {
		let body;
		try {
			body = await readJson(request);
		} catch (error) {
			if (error.status === 413) return problem(response, 413, 'The document is too large', 'A source is at most 512 KiB.');
			return problem(response, 400, 'Invalid request', error.message);
		}
		const { name, source } = body;
		if (typeof name !== 'string' || name.length < 1 || name.length > 100) {
			return problem(response, 400, 'Invalid name', 'name is required, 1 to 100 characters.');
		}
		if (typeof source !== 'string') return problem(response, 400, 'Invalid source', 'source is required.');
		if (Buffer.byteLength(source) > MAX_SOURCE_BYTES) {
			return problem(response, 413, 'The document is too large', 'A source is at most 512 KiB.');
		}
		const id = body.id ?? deriveId(name);
		if (typeof id !== 'string' || !ID_PATTERN.test(id)) {
			return problem(response, 400, 'Invalid id', 'An id is a DNS label: lowercase letters, digits and hyphens.');
		}
		if (fleet.has(id)) return problem(response, 409, 'The integration exists', `There is already an integration "${id}".`);
		// The mock's whole validation of a new document: it must have a flow.
		if (!/\bflow\b/.test(source)) {
			return invalid(response, 422, 'The document does not pass validation', undefined, [
				{ severity: 'error', code: 'syntax-error', message: 'the document has no flow', line: 1, col: 1 }
			]);
		}
		const item = add({ id, name, state: 'stopped', version: 1, rate: 1, source });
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

		const handled = assistant.hook(response, parts, method, body) ?? access.hook(response, parts, method, body);
		if (handled !== undefined) return handled;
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
			const route = body.route ?? 'command';
			if (!ROUTES.includes(route)) return problem(response, 400, 'Invalid route', `route is one of ${ROUTES.join(', ')}.`);
			failNext.push({
				route,
				status: Number.isInteger(body.status) ? body.status : 500,
				title: typeof body.title === 'string' ? body.title : 'The mock was told to fail',
				detail: typeof body.detail === 'string' ? body.detail : undefined,
				code: typeof body.code === 'string' ? body.code : undefined,
				field: typeof body.field === 'string' ? body.field : undefined,
				diagnostics: Array.isArray(body.diagnostics) ? body.diagnostics : undefined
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
			if (parts.length === 3 && parts[2] === 'traces' && method === 'POST') return traces.hook(response, item, body);
			if (parts.length === 3 && parts[2] === 'version' && method === 'POST') {
				// Someone else saves a version: the latest, with one option changed.
				const latest = latestOf(item);
				const graph = structuredClone(latest.graph);
				const step = graph.flows[0]?.steps[0];
				// A timer's period, or a listener's timeout.
				const key = step && ('period' in step.options || !('timeout' in step.options) ? 'period' : 'timeout');
				if (step) step.options[key] = (Number(step.options[key]) || 1000) + 1;
				const canonical = canonicalOf(graph, latest.canonical);
				const version = { number: latest.number + 1, createdAt: iso(), author: 'human', by: LOCAL, declared: latest.declared ?? [], source: canonical, canonical, graph };
				if (typeof body.message === 'string') version.message = body.message;
				item.versions.push(version);
				touch(item);
				return json(response, 200, versionSummary(item, version));
			}
			if (parts.length === 3 && parts[2] === 'ungrantable-version' && method === 'POST') {
				// A version that needs a target known only per message: the sandbox cannot grant it.
				const latest = latestOf(item);
				const flow = latest.graph.flows[0];
				const step = flow?.steps[flow.steps.length - 1];
				const target = typeof body.target === 'string' && body.target ? body.target : '${host}:443';
				const declared = [...(latest.declared ?? []), { flow: flow?.id, step: step?.id, kind: 'net.connect', target }];
				const version = {
					number: latest.number + 1,
					createdAt: iso(),
					author: 'human',
					by: LOCAL,
					declared,
					message: typeof body.message === 'string' ? body.message : 'Post to the host each message names',
					source: latest.source,
					canonical: latest.canonical,
					graph: structuredClone(latest.graph)
				};
				item.versions.push(version);
				touch(item);
				return json(response, 200, versionDetail(item, version));
			}
			if (parts.length === 3 && parts[2] === 'load' && method === 'POST') {
				item.load = Number.isInteger(body.inFlight) && body.inFlight >= 0 ? body.inFlight : undefined;
				return json(response, 200, { load: item.load ?? null });
			}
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
				force(item, body.state, body.reason);
				touch(item);
				return json(response, 200, summary(item));
			}
			if (parts.length === 3 && parts[2] === 'revert-next' && method === 'POST') {
				item.revertNext = {
					reason:
						typeof body.reason === 'string'
							? body.reason.slice(0, 500)
							: 'the new version was not ready within the rollout deadline: its instance kept exiting (runtime exited with status 1)',
					afterMs: Number.isInteger(body.afterMs) && body.afterMs > 0 ? Math.min(body.afterMs, 60_000) : 3000
				};
				return json(response, 200, { revertNext: item.revertNext });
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

	/** The sign-in, the issuer's stand-in, and the MCP endpoint: outside /api. */
	async function outside(request, response, url) {
		if (url.pathname.startsWith('/auth/')) return access.authRoute(request, response, url);
		if (url.pathname === '/__mock/issuer' && request.method === 'GET') return access.issuerPage(response, url);
		if (url.pathname === '/__mock/issuer/submit' && request.method === 'GET') return access.issuerSubmit(response, url);
		return assistant.mcp(request, response);
	}

	const server = createServer((request, response) => {
		const url = new URL(request.url ?? '/', 'http://mock');
		const route =
			url.pathname.startsWith('/auth/') || url.pathname === '/mcp' || url.pathname.startsWith('/__mock/issuer')
				? outside
				: url.pathname.startsWith('/api/')
					? api
					: url.pathname.startsWith('/__mock/')
						? hooks
						: files;
		route(request, response, url).catch((error) => {
			if (response.headersSent) response.destroy();
			else problem(response, 500, 'The mock failed', String(error?.message ?? error));
		});
	});

	const access = createAccess({ json, problem, iso, closeStreams });

	const traces = createTraces({
		fleet,
		iso,
		json,
		problem,
		readJson,
		access,
		deployedOf,
		versionOf,
		capabilitiesOfVersion,
		touch,
		pingMs
	});

	const assistant = createAssistant({
		fleet,
		iso,
		json,
		problem,
		broadcast,
		readJson,
		versionOf,
		deployedOf,
		lineDiff,
		changesOf,
		deploy,
		play,
		stop,
		scale,
		capabilitiesOfVersion,
		touch,
		access,
		traces,
		pingMs,
		turnDelayMs: options.turnDelayMs,
		sentinelRunMs: options.sentinelRunMs
	});

	reset();
	dirty.clear();
	removed.clear();
	const timers = [
		setInterval(tick, tickMs),
		setInterval(flush, deltaMs),
		setInterval(ping, Math.min(pingMs, 1000)),
		setInterval(autoscaleTick, Math.max(50, Math.round(autoscaleMs / 3)))
	];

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
			assistant.close();
			traces.close();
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
