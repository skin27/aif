// Slice 5 of the mock Factory: trace mode and replay. Each running instance
// of an integration keeps a message history of its own (seeded at reset):
// executions of messages, their transitions, and the message at each state.
// Integration `orders` gets orders through intake, review and fulfil (which
// asks price over a flow link): one fails at fulfil/ask-price (its header
// `amount` is not a number), one was handled by intake's error route and has
// a value the history did not store (it cannot be replayed), one has a body
// cut in the answer, and every message carries a masked `Authorization`.
// `pricing` runs two instances, each with its own history; its bodies are
// base64 and bytes. Others get a few executions of their one flow (ticker's
// have no body).
//
// The routes: the trace profile (PUT tracing), the list (merged over the
// instances, filtered, newest first), an execution (with `related`, every
// execution of its message on its instance), the message at a state (with
// `parent`; it needs access to payloads), replay (a dry run first; the
// replay sends its hash; corrections need access to payloads), the live
// stream (`trace-events`), runs in the sandbox, and what shares need.
//
// Hooks, at POST /__mock/integrations/{id}/traces, each optional:
//
//   {}                                   answers the executions: id, status, flow, messageId, instance
//   {"expire":"<traceId>"|"all"}         the history no longer holds it (410 expired)
//   {"gone":"<instance>"|true}           the instance is gone (410 instance-gone; it leaves the list)
//   {"timeout":2}                        the next 2 reads of an execution, a state or a replay answer
//                                        503 trace-timeout ("searching")
//   {"unavailable":1}                    the next read answers 503 instance-unavailable
//   {"slow":"<instance>"|true|false}     that instance does not answer the list in time (busy):
//                                        it is listed with reason timeout
//   {"unreachable":"<instance>"|false}   that instance cannot be reached by the list
//   {"append":2,"status":"failed"}       two new executions end now, sent on the live stream
//   {"gap":{"instance":"...","reason":"expired"}}   a gap (expired, replaced, behind), sent on the live stream
//   {"live":3000}                        a new execution every 3 s on the live stream (0: off)

import { createHash } from 'node:crypto';

const MASK = new Set(['authorization', 'cookie', 'x-api-key', 'proxy-authorization']);
const PROFILES = ['off', 'marked', 'all'];
const STATUSES = ['completed', 'handled', 'failed', 'rolled_back', 'rollback_failed'];
const MAX_BYTES = 536_870_912;
const RETENTION_MS = 86_400_000;
const MAX_VALUE_BYTES = 262_144;
const DRY_RUN_MS = 10 * 60_000;
const NEEDS_PAYLOADS = 'needs access to payloads';

const sha256 = (text) => createHash('sha256').update(text).digest('hex');
const opaque = (instance, exec) => Buffer.from(JSON.stringify({ i: instance, e: exec })).toString('base64url');

/** A message as the history gives it: credential headers masked and listed. */
function message(headers, body, bodyType, extra = {}) {
	const out = { headers: {}, bodyType, masked: [], incomplete: [...(extra.incomplete ?? [])], truncated: [...(extra.truncated ?? [])] };
	for (const [name, value] of Object.entries(headers)) {
		if (MASK.has(name.toLowerCase())) {
			out.headers[name] = '***';
			out.masked.push(name);
		} else if (!out.incomplete.includes(name)) out.headers[name] = value;
	}
	if (bodyType !== 'none' && !out.incomplete.includes('body')) out.body = body;
	return out;
}

/**
 * @param {object} env What the routes need of the rest of the mock.
 */
export function createTraces(env) {
	const { fleet, iso, json, problem, readJson, access, deployedOf, versionOf, capabilitiesOfVersion } = env;
	const pingMs = env.pingMs ?? 15_000;

	/** Per integration: { profile, executions, states, seq, gone, slow, unreachable, timeouts, unavailable, dryRuns, liveTimer } */
	const data = new Map();
	/** Open live streams: { response, id, filter, identity, lastPing } */
	const streams = new Set();
	let pinger;

	function dataOf(item) {
		let entry = data.get(item.id);
		if (!entry) {
			entry = {
				profile: 'all',
				executions: [],
				states: new Map(),
				seq: 0,
				messageSeq: 100,
				gone: new Set(),
				slow: new Set(),
				unreachable: new Set(),
				timeouts: 0,
				unavailable: 0,
				dryRuns: new Map(),
				liveTimer: undefined
			};
			data.set(item.id, entry);
		}
		return entry;
	}

	function graphOf(item, version = item.version) {
		return (versionOf(item, version) ?? deployedOf(item)).graph;
	}

	function stepOf(graph, flowId, stepId) {
		return graph.flows.find((flow) => flow.id === flowId)?.steps.find((step) => step.id === stepId);
	}

	// --- building executions -----------------------------------------------------

	/** Starts an execution on an instance; its transitions are added in log order. */
	function begin(item, d, instance, messageId, flow, startMs, replayed = false) {
		const graph = graphOf(item);
		const execution = { id: '', instance, version: item.version, messageId, flow, transitions: [], replayed, first: undefined, clock: startMs };
		const at = (flowId, stepId, status, msg, extra = {}) => {
			const state = `s${++d.seq}`;
			const transition = { state, flow: flowId, status, time: iso(execution.clock) };
			if (stepId) {
				transition.step = stepId;
				const node = stepOf(graph, flowId, stepId);
				if (node) {
					transition.kind = node.kind;
					transition.scheme = node.function;
				}
			}
			if (!execution.first) {
				execution.first = state;
				execution.id = opaque(instance, state);
			}
			transition.exec = execution.first;
			if (extra.parent) transition.parent = extra.parent;
			if (extra.durationMs !== undefined) transition.durationMs = extra.durationMs;
			if (extra.error) transition.error = extra.error.slice(0, 500);
			if (extra.link !== undefined) transition.link = extra.link;
			execution.transitions.push(transition);
			d.states.set(state, { message: structuredClone(msg), execution, transition });
			execution.clock += Math.max(1, Math.round(extra.durationMs ?? 1));
			return state;
		};
		return { execution, at };
	}

	/** Ends an execution with its exchange transition, and keeps it. */
	function end(d, execution, flow, status, parent, failedAt, error) {
		const state = `s${++d.seq}`;
		const transition = { state, flow, status: `exchange.${status}`, time: iso(execution.clock), exec: execution.first };
		if (parent) transition.parent = parent;
		execution.transitions.push(transition);
		const last = d.states.get(parent);
		d.states.set(state, { message: structuredClone(last?.message ?? message({}, undefined, 'none')), execution, transition });
		execution.status = status;
		execution.startedAt = execution.transitions[0].time;
		execution.endedAt = transition.time;
		if (failedAt) execution.failedAt = failedAt;
		if (error) execution.error = error.slice(0, 500);
		d.executions.push(execution);
		return execution;
	}

	/**
	 * One order through orders: intake routes it by amount to review or to
	 * fulfil; fulfil asks price over a flow link. `amount` that is not a
	 * number fails price, and so fulfil at ask-price. Answers the executions.
	 */
	function order(item, d, instance, startMs, amount, options = {}) {
		const messageId = options.messageId ?? `ORD-${++d.messageSeq}`;
		const auth = { Authorization: 'Bearer eyJhbGciOiJIUzI1NiJ9.secret', 'X-Customer': `C-${(d.messageSeq * 7) % 97}` };
		const made = [];
		// intake
		const intake = begin(item, d, instance, messageId, 'intake', startMs);
		let msg = message(auth, String(amount), 'string');
		const tick = intake.at('intake', 'tick', 'received', msg);
		msg = message({ ...auth, amount: String(amount) }, String(amount), 'string');
		const amountState = intake.at('intake', 'amount', 'completed', msg, { parent: tick, durationMs: 0.4 });
		if (options.handled) {
			// The order is too large to make: the step fails and intake's error route takes it.
			const failedMsg = message({ ...auth, amount: String(amount), 'X-Attachment': 'x'.repeat(400_000) }, String(amount), 'string', { incomplete: ['X-Attachment'] });
			const failed = intake.at('intake', 'make-order', 'failed', failedMsg, { parent: amountState, durationMs: 2.1, error: 'setbody: the order with its attachment is larger than 256 KiB' });
			const caught = intake.at('intake', 'retry', 'caught', failedMsg, { parent: failed, durationMs: 0.6, error: 'setbody: the order with its attachment is larger than 256 KiB' });
			made.push(end(d, intake.execution, 'intake', 'handled', caught, 'intake/make-order', 'setbody: the order with its attachment is larger than 256 KiB'));
			return made;
		}
		const body = { id: messageId, amount };
		msg = message({ ...auth, amount: String(amount) }, body, 'json');
		const make = intake.at('intake', 'make-order', 'completed', msg, { parent: amountState, durationMs: 1.3 });
		const large = typeof amount === 'number' && amount > 50;
		const routed = intake.at('intake', 'by-amount', 'routed', msg, { parent: make, durationMs: 0.2, link: large ? 0 : 1 });
		const sent = intake.at('intake', large ? 'to-review' : 'to-fulfil', 'completed', msg, { parent: routed, durationMs: 0.3 });
		made.push(end(d, intake.execution, 'intake', 'completed', sent));

		let into = sent;
		let clock = intake.execution.clock + 3;
		if (large) {
			const review = begin(item, d, instance, messageId, 'review', clock);
			const next = review.at('review', 'next', 'received', msg, { parent: sent });
			let approved = message({ ...auth, amount: String(amount), approved: 'true' }, body, 'json');
			if (options.cut) {
				// A note too long for the answer: the body is cut here.
				const note = `Order ${messageId} for ${amount}: ` + 'line item; '.repeat(400);
				approved = message({ ...auth, amount: String(amount), approved: 'true' }, note.slice(0, 2048), 'string', {
					truncated: [{ key: 'body', size: 300_000, kept: 2048 }]
				});
			}
			const approve = review.at('review', 'approve', 'completed', approved, { parent: next, durationMs: 0.5 });
			const out = review.at('review', 'to-fulfil', 'completed', approved, { parent: approve, durationMs: 0.3 });
			made.push(end(d, review.execution, 'review', 'completed', out));
			into = out;
			msg = approved;
			clock = review.execution.clock + 3;
		}

		const fulfil = begin(item, d, instance, messageId, 'fulfil', clock);
		made.push(fulfilRun(d, fulfil, into, msg, amount, auth, body));
		return made;
	}

	/** The run of fulfil from its queue: price, then the log. */
	function fulfilRun(d, run, parent, msg, amount, auth, body) {
		const number = typeof amount === 'number' ? amount : Number(amount);
		const next = run.at('fulfil', 'next', 'received', msg, { parent });
		const into = run.at('price', 'in', 'received', msg, { parent: next });
		if (!Number.isFinite(number)) {
			const error = `jq: .amount: ${JSON.stringify(String(amount))} is not a number`;
			run.at('price', 'total', 'failed', msg, { parent: into, durationMs: 1.8, error });
			const ask = run.at('fulfil', 'ask-price', 'failed', msg, { parent: next, durationMs: 3.4, error: `flowlink price: step total: ${error}` });
			return end(d, run.execution, 'fulfil', 'failed', ask, 'fulfil/ask-price', `flowlink price: step total: ${error}`);
		}
		const priced = message({ ...auth, amount: String(amount) }, { ...body, total: Number(number.toFixed(2)) }, 'json');
		run.at('price', 'total', 'completed', priced, { parent: into, durationMs: 1.2 });
		const ask = run.at('fulfil', 'ask-price', 'completed', priced, { parent: next, durationMs: 2.6 });
		const done = run.at('fulfil', 'done', 'completed', priced, { parent: ask, durationMs: 0.8 });
		return end(d, run.execution, 'fulfil', 'completed', done);
	}

	/** One message through the one flow of a simple integration. */
	function simple(item, d, instance, startMs, index, failed = false) {
		const graph = graphOf(item);
		const flow = graph.flows[0];
		if (!flow) return [];
		const messageId = `${item.id.toUpperCase()}-${++d.messageSeq}`;
		const run = begin(item, d, instance, messageId, flow.id, startMs);
		const listener = flow.steps[0]?.function === 'as2';
		const ticker = flow.steps[0]?.function === 'timer';
		let msg = listener
			? message({ 'AS2-From': 'partner-a', 'Content-Type': 'application/edi-x12' }, Buffer.from(`ISA*00*PRICE*${index}~`).toString('base64'), 'base64')
			: ticker
				? message({ fired: String(index) }, undefined, 'none')
				: message({}, `tick ${index}`, 'string');
		let parent = run.at(flow.id, flow.steps[0].id, 'received', msg);
		for (const step of flow.steps.slice(1)) {
			if (step.kind === 'error') continue;
			if (step.id === 'currencies') msg = message({ ...msg.headers, currencies: ['EUR', 'USD'] }, `EUR,USD;${index}`, 'bytes');
			if (failed && step === flow.steps[flow.steps.length - 1]) {
				const error = 'log: the disk is full';
				const failure = run.at(flow.id, step.id, 'failed', msg, { parent, durationMs: 1.1, error });
				return [end(d, run.execution, flow.id, 'failed', failure, `${flow.id}/${step.id}`, error)];
			}
			parent = run.at(flow.id, step.id, 'completed', msg, { parent, durationMs: 0.7 + (index % 3) * 0.4 });
		}
		return [end(d, run.execution, flow.id, 'completed', parent)];
	}

	/** The instances that hold histories now: those that run, ready or not. */
	function runningInstances(item) {
		return item.instances.filter((instance) => instance.state !== 'exited');
	}

	function seed(item) {
		const d = dataOf(item);
		const instances = runningInstances(item);
		if (instances.length === 0) return;
		const now = Date.now();
		if (item.id === 'orders') {
			const instance = instances[0].id;
			const amounts = [12, 73, 41, 88, 9, 64, 23];
			amounts.forEach((amount, index) => order(item, d, instance, now - (20 - index) * 60_000, amount, { cut: amount === 88 }));
			order(item, d, instance, now - 9 * 60_000, 'seventy', { messageId: 'ORD-FAIL' });
			order(item, d, instance, now - 7 * 60_000, 31, { handled: true, messageId: 'ORD-HANDLED' });
			order(item, d, instance, now - 4 * 60_000, 37);
			return;
		}
		instances.forEach((instance, which) => {
			for (let index = 0; index < 4; index++) {
				simple(item, d, instance.id, now - (15 - index * 3 - which) * 60_000, index + which * 10, item.id === 'pricing' && which === 1 && index === 2);
			}
		});
	}

	function reset() {
		for (const entry of data.values()) clearInterval(entry.liveTimer);
		data.clear();
		for (const item of fleet.values()) seed(item);
	}

	// --- what the routes answer --------------------------------------------------

	function summaryOf(execution) {
		const out = {
			id: execution.id,
			instance: execution.instance,
			version: execution.version,
			messageId: execution.messageId,
			flow: execution.flow,
			status: execution.status,
			startedAt: execution.startedAt,
			endedAt: execution.endedAt,
			durationMs: Math.max(0, Date.parse(execution.endedAt) - Date.parse(execution.startedAt))
		};
		if (execution.failedAt) out.failedAt = execution.failedAt;
		if (execution.error) out.error = execution.error;
		if (execution.replayed) out.replayed = true;
		return out;
	}

	function tracingOf(item) {
		const d = dataOf(item);
		const instances = runningInstances(item)
			.filter((instance) => !d.gone.has(instance.id))
			.map((instance) => {
				const held = d.executions.filter((execution) => execution.instance === instance.id && !execution.expired);
				const out = { instance: instance.id, bytes: d.profile === 'off' ? 0 : 4096 + held.reduce((sum, execution) => sum + execution.transitions.length * 380, 0), failed: false };
				const oldest = held.map((execution) => execution.startedAt).sort()[0];
				if (oldest && d.profile !== 'off') out.oldest = oldest;
				return out;
			});
		return { profile: d.profile, maxBytes: MAX_BYTES, retentionMs: RETENTION_MS, maxValueBytes: MAX_VALUE_BYTES, instances };
	}

	/** The execution of an id, and why it cannot be had, as a Problem's fields. */
	function find(item, traceId) {
		const d = dataOf(item);
		const execution = d.executions.find((candidate) => candidate.id === traceId);
		if (!execution) {
			// An id that names an instance that is gone is gone, whatever it was.
			try {
				const named = JSON.parse(Buffer.from(traceId, 'base64url').toString('utf8'));
				if (named?.i && !item.instances.some((instance) => instance.id === named.i)) {
					return { refusal: { status: 410, title: 'Gone', detail: `Instance ${named.i} is gone, and its history with it.`, code: 'instance-gone' } };
				}
			} catch {
				// not one of ours
			}
			return { refusal: { status: 404, title: 'Trace not found', detail: `There is no execution "${traceId}".` } };
		}
		if (d.gone.has(execution.instance) || !item.instances.some((instance) => instance.id === execution.instance)) {
			return { refusal: { status: 410, title: 'Gone', detail: `Instance ${execution.instance} is gone, and its history with it.`, code: 'instance-gone' } };
		}
		if (execution.expired || d.profile === 'off') {
			return { refusal: { status: 410, title: 'Gone', detail: "The instance's history no longer holds this execution.", code: 'expired' } };
		}
		return { execution };
	}

	/** A one-time failure a hook asked for: a search that times out, an instance that cannot be asked. */
	function hooked(item) {
		const d = dataOf(item);
		if (d.timeouts > 0) {
			d.timeouts -= 1;
			return { status: 503, title: 'The instance did not answer in time', detail: 'The search did not finish within its time. Try again, or narrow it.', code: 'trace-timeout' };
		}
		if (d.unavailable > 0) {
			d.unavailable -= 1;
			return { status: 503, title: 'The instance cannot be asked', detail: 'It did not accept the connection.', code: 'instance-unavailable' };
		}
		return undefined;
	}

	function refuse(response, refusal) {
		const { status, title, detail, ...extra } = refusal;
		return problem(response, status, title, detail, extra);
	}

	/** Every execution of the message of `execution` on its instance, in log order. */
	function relatedOf(item, execution) {
		const d = dataOf(item);
		return d.executions
			.filter((other) => other.instance === execution.instance && other.messageId === execution.messageId && !other.expired)
			.flatMap((other) => other.transitions)
			.sort((a, b) => Number(a.state.slice(1)) - Number(b.state.slice(1)));
	}

	function traceOut(item, execution, related) {
		const transitions = related ? relatedOf(item, execution) : execution.transitions;
		const out = {
			id: execution.id,
			exec: execution.first,
			instance: execution.instance,
			messageId: execution.messageId,
			transitions: transitions.map((transition) => ({ ...transition })),
			truncated: false
		};
		if (execution.status) out.status = execution.status;
		return out;
	}

	/**
	 * The message at a state of a trace, as `GET .../states/{stateId}` answers
	 * it: `{ body }` or `{ refusal }`. Used by shares too.
	 */
	function readState(item, traceId, stateId, parent, identity) {
		if (!identity?.payloads) return { refusal: { status: 403, title: 'Forbidden', detail: NEEDS_PAYLOADS, code: 'forbidden' } };
		const failure = hooked(item);
		if (failure) return { refusal: failure };
		const found = find(item, traceId);
		if (found.refusal) return found;
		const d = dataOf(item);
		const states = new Set(relatedOf(item, found.execution).map((transition) => transition.state));
		const entry = states.has(stateId) ? d.states.get(stateId) : undefined;
		if (!entry) return { refusal: { status: 404, title: 'State not found', detail: `The trace has no state "${stateId}".` } };
		const body = { state: stateId, transition: { ...entry.transition }, message: structuredClone(entry.message) };
		if (parent && entry.transition.parent) {
			const above = d.states.get(entry.transition.parent);
			body.parent = above
				? { state: entry.transition.parent, transition: { ...above.transition }, message: structuredClone(above.message) }
				: { state: entry.transition.parent, error: 'expired' };
		}
		return { body, entry };
	}

	// --- the live stream -----------------------------------------------------------

	function sendEvent(stream, event, payload) {
		stream.response.write(`event: ${event}\ndata: ${JSON.stringify(payload)}\n\n`);
		stream.lastWrite = Date.now();
	}

	function matches(stream, summary) {
		const { flow, step, status } = stream.filter;
		if (status && summary.status !== status) return false;
		if (flow && summary.flow !== flow) return false;
		if (step) {
			const execution = dataOf(fleet.get(stream.id)).executions.find((candidate) => candidate.id === summary.id);
			if (!execution?.transitions.some((transition) => transition.step === step && (!flow || transition.flow === flow))) return false;
		}
		return true;
	}

	function told(item, executions) {
		for (const execution of executions) {
			const summary = summaryOf(execution);
			for (const stream of streams) if (stream.id === item.id && matches(stream, summary)) sendEvent(stream, 'trace.appended', summary);
		}
	}

	function openStream(request, response, item, url, identity) {
		response.writeHead(200, {
			'Content-Type': 'text/event-stream',
			'Cache-Control': 'no-store',
			Connection: 'keep-alive',
			'X-Accel-Buffering': 'no'
		});
		const filter = {};
		for (const key of ['flow', 'step', 'status']) {
			const value = url.searchParams.get(key);
			if (value) filter[key] = value;
		}
		const stream = { response, id: item.id, filter, identity, lastPing: Date.now() };
		streams.add(stream);
		request.on('close', () => streams.delete(stream));
		// The first bytes: a comment, so that the browser opens the stream at once.
		response.write(': open\n\n');
		pinger ??= setInterval(() => {
			const now = Date.now();
			for (const open of streams) {
				if (now - open.lastPing < pingMs) continue;
				open.lastPing = now;
				sendEvent(open, 'ping', { at: iso(now) });
			}
		}, Math.min(pingMs, 1000));
	}

	/** Closes the live streams whose user matches: a session that ended, a token deleted. */
	function closeStreams(match) {
		for (const stream of [...streams]) {
			if (!match(stream.identity)) continue;
			streams.delete(stream);
			stream.response.end();
		}
	}

	/** New executions end now, on the instance that holds the newest history. */
	function appendNew(item, count, status) {
		const d = dataOf(item);
		const instances = runningInstances(item).filter((instance) => !d.gone.has(instance.id));
		if (instances.length === 0 || d.profile === 'off') return [];
		const made = [];
		for (let index = 0; index < count; index++) {
			const instance = instances[index % instances.length].id;
			const start = Date.now() - 20 + index;
			if (item.id === 'orders') {
				const executions = order(item, d, instance, start, status === 'failed' ? 'unknown' : 20 + ((d.messageSeq * 13) % 30));
				made.push(executions[executions.length - 1]);
				told(item, executions);
			} else {
				const executions = simple(item, d, instance, start, d.messageSeq, status === 'failed');
				made.push(...executions);
				told(item, executions);
			}
		}
		return made;
	}

	// --- replay --------------------------------------------------------------------

	function hashOf(item, traceId, request) {
		const set = request.set ? Object.fromEntries(Object.entries(request.set).sort(([a], [b]) => (a < b ? -1 : 1))) : undefined;
		return sha256(JSON.stringify({ integration: item.id, traceId, state: request.state, from: request.from ?? null, after: request.after ?? false, set: set ?? null, unset: request.unset ?? null, body: request.body ?? null }));
	}

	/** What is wrong with a replay request, as a Problem's fields; undefined when it is fine. */
	function replayRefusal(body) {
		if (typeof body.state !== 'string' || body.state === '') return { status: 400, title: 'Invalid replay', detail: 'state is required.', field: 'state' };
		if (typeof body.dryRun !== 'boolean') return { status: 400, title: 'Invalid replay', detail: 'dryRun is true or false.', field: 'dryRun' };
		if (body.from !== undefined && typeof body.from !== 'string') return { status: 400, title: 'Invalid replay', detail: 'from is a step id.', field: 'from' };
		if (body.set !== undefined) {
			if (typeof body.set !== 'object' || body.set === null || Array.isArray(body.set)) return { status: 400, title: 'Invalid replay', detail: 'set is an object of headers.', field: 'set' };
			const entries = Object.entries(body.set);
			if (entries.length > 50) return { status: 400, title: 'Invalid replay', detail: 'At most 50 headers are set.', field: 'set' };
			for (const [name, value] of entries) {
				if (typeof value !== 'string' || value.length > 65_536) return { status: 400, title: 'Invalid replay', detail: `set.${name} is text of at most 64 KiB.`, field: 'set' };
				if (value === '***') return { status: 400, title: 'Invalid replay', detail: `set.${name} is ***: a masked value is never sent back.`, field: 'set' };
				if (name.toLowerCase() === 'message-id') return { status: 400, title: 'Invalid replay', detail: 'Message-Id cannot be set.', field: 'set' };
			}
		}
		if (body.unset !== undefined && (!Array.isArray(body.unset) || body.unset.length > 50 || body.unset.some((name) => typeof name !== 'string'))) {
			return { status: 400, title: 'Invalid replay', detail: 'unset is a list of at most 50 header names.', field: 'unset' };
		}
		if (body.body !== undefined && (typeof body.body !== 'string' || Buffer.byteLength(body.body) > 4 * 1024 * 1024)) {
			return { status: 400, title: 'Invalid replay', detail: 'body is text of at most 4 MiB.', field: 'body' };
		}
		return undefined;
	}

	/** What DIF would plan for the request: the item of a dry run. */
	function plan(item, execution, entry, request) {
		const out = { messageId: execution.messageId, flow: entry.transition.flow, state: request.state };
		if (request.from) out.step = request.from;
		else if (entry.transition.step) {
			out.step = entry.transition.step;
			out.after = true;
		}
		if (request.after) out.after = true;
		const warnings = [];
		const corrected = request.set || request.unset || request.body !== undefined;
		for (const name of Object.keys(request.set ?? {})) {
			if (entry.message.masked.some((masked) => masked.toLowerCase() === name.toLowerCase())) {
				warnings.push(`${name} was masked in the history: the replay sends the value you set.`);
			}
		}
		if (!corrected && execution.status === 'failed') warnings.push('Replayed as it was, it may fail the same way.');
		if (warnings.length > 0) out.warnings = warnings;
		if (entry.message.incomplete.length > 0) out.error = `values the history did not store: ${entry.message.incomplete.join(', ')}`;
		else if (lastOf(item, execution)?.status === 'completed') {
			// As DIF does without force: a message whose last execution (or replay) completed is done.
			out.skipped = 'its last execution completed: the message is not replayed again';
		}
		return out;
	}

	/** The last execution of the message of `execution` on its instance, replays included. */
	function lastOf(item, execution) {
		const d = dataOf(item);
		const order = (candidate) => Number(candidate.first.slice(1));
		return d.executions
			.filter((other) => other.instance === execution.instance && other.messageId === execution.messageId && !other.expired)
			.sort((a, b) => order(a) - order(b))
			.at(-1);
	}

	/**
	 * Runs the replay as DIF does: the message at `state` (with the
	 * corrections) enters at `from`; without `from` it continues after the
	 * step that made `state`. A new execution of the same message, whose
	 * first transition is `replayed`; what it puts on a queue goes on in the
	 * next flow, as other executions of the message. Answers the replayed
	 * execution and how many steps ran.
	 */
	function runReplay(item, execution, entry, request) {
		const d = dataOf(item);
		const graph = graphOf(item);
		const headers = { ...entry.message.headers };
		for (const name of request.unset ?? []) delete headers[name];
		Object.assign(headers, request.set ?? {});
		// What the history masked stays as the runtime holds it: the mock keeps a stand-in.
		for (const name of entry.message.masked) if (headers[name] === '***') headers[name] = 'Bearer eyJhbGciOiJIUzI1NiJ9.secret';
		const raw = { headers, body: entry.message.body, bodyType: entry.message.bodyType };
		if (request.body !== undefined) {
			// A replaced body is text.
			raw.body = request.body;
			raw.bodyType = 'string';
		}
		const flowId = entry.transition.flow;
		const flow = graph.flows.find((candidate) => candidate.id === flowId);
		let entryStep = request.from;
		if (!entryStep) {
			const made = flow?.steps.find((step) => step.id === entry.transition.step);
			entryStep = made?.links[0]?.target;
		}
		const chain = walk(item, d, execution, flowId, entryStep, raw, request.state, true);
		const replayed = chain.executions[0];
		replayed.replayed = true;
		told(item, chain.executions);
		return { made: replayed, steps: chain.steps };
	}

	/** The number in a message: its header amount, else its body's. */
	function amountOf(raw) {
		const value = raw.headers.amount !== undefined ? raw.headers.amount : typeof raw.body === 'object' && raw.body ? raw.body.amount : raw.body;
		const number = Number(value);
		return { value, number: value === '' || value === undefined ? Number.NaN : number };
	}

	/** Walks a flow from a step, as its steps do, into the flows its queues reach. */
	function walk(item, d, execution, flowId, entryStep, raw, parentState, replayed) {
		const graph = graphOf(item);
		const executions = [];
		let steps = 0;
		let flow = graph.flows.find((candidate) => candidate.id === flowId);
		let run = begin(item, d, execution.instance, execution.messageId, flowId, Date.now() - 10, replayed);
		const snapshot = () => message(raw.headers, raw.body, raw.bodyType);
		let parent = parentState;
		if (replayed) parent = run.at(flowId, entryStep ?? entry0(flow), 'replayed', snapshot(), { parent });
		let current = entryStep;
		const seen = new Set();
		for (;;) {
			const step = current ? flow?.steps.find((candidate) => candidate.id === current) : undefined;
			if (!step || step.kind === 'error' || seen.has(`${flow.id}/${step.id}`)) {
				executions.push(end(d, run.execution, flow?.id ?? flowId, 'completed', parent));
				break;
			}
			seen.add(`${flow.id}/${step.id}`);
			steps += 1;
			let next = step.links[0]?.target;
			if (step.function === 'flowlink' && step.options?.targetFlowId === 'price') {
				// fulfil asks price for the total: a number, or it fails.
				const { value, number } = amountOf(raw);
				const into = run.at('price', 'in', 'received', snapshot(), { parent });
				if (!Number.isFinite(number)) {
					const error = `jq: .amount: ${JSON.stringify(String(value))} is not a number`;
					run.at('price', 'total', 'failed', snapshot(), { parent: into, durationMs: 1.8, error });
					const failed = run.at(flow.id, step.id, 'failed', snapshot(), { parent, durationMs: 3.4, error: `flowlink price: step total: ${error}` });
					executions.push(end(d, run.execution, flow.id, 'failed', failed, `${flow.id}/${step.id}`, `flowlink price: step total: ${error}`));
					break;
				}
				raw.body = { ...(typeof raw.body === 'object' && raw.body ? raw.body : { id: execution.messageId }), amount: number, total: Number(number.toFixed(2)) };
				raw.bodyType = 'json';
				raw.headers = { ...raw.headers, amount: String(number) };
				run.at('price', 'total', 'completed', snapshot(), { parent: into, durationMs: 1.2 });
				parent = run.at(flow.id, step.id, 'completed', snapshot(), { parent, durationMs: 2.6 });
			} else if (step.function === 'setheader') {
				const option = step.options?.value;
				const value = typeof option === 'string' ? option.replaceAll('${body}', typeof raw.body === 'string' ? raw.body : JSON.stringify(raw.body ?? '')) : option;
				raw.headers = { ...raw.headers, [step.options?.name ?? 'header']: value };
				parent = run.at(flow.id, step.id, 'completed', snapshot(), { parent, durationMs: 0.4 });
			} else if (step.function === 'setbody' && flow.id === 'intake') {
				const { value, number } = amountOf(raw);
				raw.body = { id: execution.messageId, amount: Number.isFinite(number) ? number : value };
				raw.bodyType = 'json';
				parent = run.at(flow.id, step.id, 'completed', snapshot(), { parent, durationMs: 1.3 });
			} else if (step.kind === 'router') {
				const { number } = amountOf(raw);
				const link = Number.isFinite(number) && number > 50 ? 0 : 1;
				next = step.links[link]?.target ?? step.links[0]?.target;
				parent = run.at(flow.id, step.id, 'routed', snapshot(), { parent, durationMs: 0.2, link: step.links[link] ? link : 0 });
			} else if (step.kind === 'source') {
				parent = run.at(flow.id, step.id, 'received', snapshot(), { parent });
			} else {
				parent = run.at(flow.id, step.id, 'completed', snapshot(), { parent, durationMs: 0.6 });
			}
			// A queue goes on in the next flow, as another execution of the message.
			const onward = graph.links.find((link) => link.from === flow.id && link.step === step.id && link.kind === 'queue');
			if (!next && onward) {
				executions.push(end(d, run.execution, flow.id, 'completed', parent));
				flow = graph.flows.find((candidate) => candidate.id === onward.to);
				if (!flow) break;
				run = begin(item, d, execution.instance, execution.messageId, flow.id, run.execution.clock + 3, false);
				const source = entry0(flow);
				parent = run.at(flow.id, source, 'received', snapshot(), { parent });
				current = flow.steps.find((candidate) => candidate.id === source)?.links[0]?.target;
				continue;
			}
			current = next;
		}
		return { executions, steps };
	}

	/** The step a flow starts at. */
	function entry0(flow) {
		return flow?.source ?? flow?.steps[0]?.id;
	}

	/**
	 * A replay as an approved change request makes it: the dry run it was
	 * proposed with is the plan; the state must still be readable.
	 */
	function executeReplay(item, replay) {
		const found = find(item, replay.traceId);
		if (found.refusal) return { ok: false, outcome: `Not replayed: ${found.refusal.detail}` };
		const entry = dataOf(item).states.get(replay.state);
		if (!entry) return { ok: false, outcome: 'Not replayed: the state can no longer be read.' };
		if (entry.message.incomplete.length > 0) return { ok: false, outcome: `Not replayed: values the history did not store: ${entry.message.incomplete.join(', ')}.` };
		const planned = plan(item, found.execution, entry, replay);
		if (planned.skipped) return { ok: false, outcome: `Not replayed: ${planned.skipped}.` };
		const { made } = runReplay(item, found.execution, entry, replay);
		return { ok: true, outcome: `Replayed ${found.execution.messageId}: it ${made.status}. New execution ${made.id}.`, traceId: made.id };
	}

	/** The dry run of a replay the assistant proposes: undefined when the trace or state cannot be read. */
	function dryRunFor(item, replay) {
		const found = find(item, replay.traceId);
		if (found.refusal) return undefined;
		const entry = dataOf(item).states.get(replay.state);
		if (!entry) return undefined;
		return plan(item, found.execution, entry, replay);
	}

	/** The newest failed execution of an integration, with the state of its failed step. */
	function failing(item) {
		const d = dataOf(item);
		const execution = [...d.executions].reverse().find((candidate) => candidate.status === 'failed' && !candidate.replayed && !candidate.expired);
		if (!execution) return undefined;
		const failedStep = execution.failedAt?.split('/')[1];
		const transition = execution.transitions.find((candidate) => candidate.status === 'failed' && candidate.step === failedStep && candidate.flow === execution.flow);
		return transition ? { execution, transition } : undefined;
	}

	// --- sandbox runs --------------------------------------------------------------

	function sandbox(item, body, response) {
		const version = body.version;
		let graph;
		let capabilities;
		if (version === undefined) {
			if (!item.draft) return problem(response, 404, 'No draft', `Integration "${item.id}" has no draft.`, { code: 'no-draft' });
			if (!item.draft.graph) return problem(response, 422, 'The draft does not pass validation', 'Its source does not parse.', { code: 'invalid-document', diagnostics: item.draft.validation?.diagnostics ?? [] });
			graph = item.draft.graph;
			capabilities = capabilitiesOfVersion({ declared: versionOf(item, item.draft.baseVersion)?.declared ?? [], graph, source: item.draft.source }).capabilities;
		} else {
			const found = Number.isInteger(version) ? versionOf(item, version) : undefined;
			if (!found) return problem(response, 404, 'Version not found', `Integration "${item.id}" has no version ${version}.`);
			graph = found.graph;
			capabilities = capabilitiesOfVersion(found).capabilities;
		}
		const flow = graph.flows.find((candidate) => candidate.id === body.flow);
		if (!flow) return problem(response, 404, 'Flow not found', `The ${version === undefined ? 'draft' : `version ${version}`} has no flow "${body.flow}".`);
		const outside = capabilities.filter((capability) => capability.flow === flow.id && capability.step !== flow.source);
		if (outside.length > 0) {
			return problem(response, 422, 'The flow is not hermetic', `Flow ${flow.id} reaches outside its process: ${outside.map((capability) => `${capability.kind} ${capability.target}`).join(', ')}.`, {
				code: 'not-hermetic',
				capabilities: outside
			});
		}
		const started = Date.now();
		let headers = { ...(body.headers ?? {}) };
		let text = body.body ?? '';
		const steps = [];
		const trail = [];
		const source = flow.steps.find((step) => step.id === flow.source) ?? flow.steps[0];
		let current = source?.links[0]?.target;
		let status = 'ok';
		let error;
		const seen = new Set();
		while (current && !seen.has(current)) {
			seen.add(current);
			const step = flow.steps.find((candidate) => candidate.id === current);
			if (!step || step.kind === 'error') break;
			trail.push(`${step.kind}:${step.id}`);
			const record = { step: step.id, kind: step.kind, scheme: step.function, durationMs: 0.3, bodyBefore: text };
			let next = step.links[0]?.target;
			if (step.function === 'setheader') {
				const raw = step.options?.value;
				const value = typeof raw === 'string' ? raw.replaceAll('${body}', text) : JSON.stringify(raw);
				headers = { ...headers, [step.options?.name ?? 'header']: value };
				record.headersSet = { [step.options?.name ?? 'header']: value };
			} else if (step.function === 'setbody') {
				if (text.includes('fail')) {
					record.error = 'setbody: the expression failed on this body (the mock fails a body that says "fail")';
					record.bodyAfter = text;
					steps.push(record);
					status = 'failed';
					error = `step ${step.id}: ${record.error}`;
					break;
				}
				const expression = String(step.options?.expression ?? '${body}');
				text = expression.replaceAll('${body}', text).replace(/\$\{jq\('\.amount'\)\}/g, () => {
					try {
						return String(JSON.parse(text).amount);
					} catch {
						return 'null';
					}
				});
			} else if (step.kind === 'router') {
				const amount = Number(headers.amount);
				const branch = step.links.find((link) => link.rule === 'when');
				next = branch && Number.isFinite(amount) && amount > 50 ? branch.target : (step.links.find((link) => link.rule === 'otherwise') ?? step.links[0])?.target;
			}
			record.bodyAfter = text;
			steps.push(record);
			current = next;
		}
		const run = { sandbox: true, flow: flow.id, status, durationMs: Math.max(1, Date.now() - started), trail, output: { headers, body: text }, steps };
		if (error) run.error = error;
		return json(response, 200, run);
	}

	// --- routes --------------------------------------------------------------------

	/** Answers a route of slice 5 under /api/integrations/{id}; `rest` is the path after the id. */
	async function route(request, response, url, item, rest, method) {
		const identity = request.identity;
		const [what, traceId, sub, stateId] = rest;
		const d = dataOf(item);

		if (what === 'tracing' && rest.length === 1) {
			if (method !== 'PUT') return problem(response, 405, 'Method not allowed');
			let body;
			try {
				body = await readJson(request);
			} catch (error) {
				return problem(response, 400, 'Invalid request', error.message);
			}
			if (!PROFILES.includes(body?.profile)) return problem(response, 400, 'Invalid profile', 'profile is off, marked or all.', { field: 'profile' });
			if (body.profile !== d.profile) {
				d.profile = body.profile;
				// Every runtime restarts with it; with off, nothing it recorded is readable.
				env.touch(item);
			}
			return json(response, 200, tracingOf(item));
		}

		if (what === 'trace-events' && rest.length === 1 && method === 'GET') return openStream(request, response, item, url, identity);

		if (what === 'sandbox-runs' && rest.length === 1) {
			if (method !== 'POST') return problem(response, 405, 'Method not allowed');
			let body;
			try {
				body = await readJson(request);
			} catch (error) {
				return problem(response, 400, 'Invalid request', error.message);
			}
			if (typeof body?.flow !== 'string' || body.flow === '') return problem(response, 400, 'Invalid run', 'flow is required.', { field: 'flow' });
			if (body.version !== undefined && !Number.isInteger(body.version)) return problem(response, 400, 'Invalid run', 'version is a whole number.', { field: 'version' });
			if (body.headers !== undefined && (typeof body.headers !== 'object' || body.headers === null || Array.isArray(body.headers) || Object.keys(body.headers).length > 50 || Object.values(body.headers).some((value) => typeof value !== 'string'))) {
				return problem(response, 400, 'Invalid run', 'headers is an object of at most 50 text values.', { field: 'headers' });
			}
			if (body.body !== undefined && (typeof body.body !== 'string' || Buffer.byteLength(body.body) > 1024 * 1024)) return problem(response, 400, 'Invalid run', 'body is text of at most 1 MiB.', { field: 'body' });
			return sandbox(item, body, response);
		}

		if (what !== 'traces') return problem(response, 404, 'Not found', `No route for ${method} ${url.pathname}.`);

		if (rest.length === 1 && method === 'GET') {
			const raw = url.searchParams.get('limit');
			const limit = raw === null ? 50 : Number(raw);
			if (!Number.isInteger(limit) || limit < 1 || limit > 200) return problem(response, 400, 'Invalid limit', 'limit is a whole number from 1 to 200.', { field: 'limit' });
			const status = url.searchParams.get('status');
			if (status !== null && !STATUSES.includes(status)) return problem(response, 400, 'Invalid status', `status is one of ${STATUSES.join(', ')}.`, { field: 'status' });
			const message = url.searchParams.get('message');
			if (message !== null && message.length > 200) return problem(response, 400, 'Invalid message', 'message is at most 200 characters.', { field: 'message' });
			const since = url.searchParams.get('since');
			if (since !== null && Number.isNaN(Date.parse(since))) return problem(response, 400, 'Invalid since', 'since is an RFC 3339 time.', { field: 'since' });
			const flow = url.searchParams.get('flow');
			const step = url.searchParams.get('step');

			const instances = runningInstances(item).filter((instance) => !d.gone.has(instance.id));
			const statuses = instances.map((instance) => {
				if (d.profile === 'off') return { instance: instance.id, answered: false, reason: 'no-history' };
				if (d.unreachable.has(instance.id) || instance.state === 'unreachable') return { instance: instance.id, answered: false, reason: 'unreachable' };
				if (d.slow.has(instance.id)) return { instance: instance.id, answered: false, reason: 'timeout' };
				return { instance: instance.id, answered: true };
			});
			const answering = new Set(statuses.filter((entry) => entry.answered).map((entry) => entry.instance));
			const traces = d.executions
				.filter((execution) => answering.has(execution.instance) && !execution.expired)
				.filter((execution) => !status || execution.status === status)
				.filter((execution) => !flow || execution.flow === flow)
				.filter((execution) => !step || execution.transitions.some((transition) => transition.step === step && (!flow || transition.flow === flow)))
				.filter((execution) => !message || execution.messageId === message)
				.filter((execution) => !since || Date.parse(execution.endedAt) >= Date.parse(since))
				.sort((a, b) => (a.endedAt < b.endedAt ? 1 : a.endedAt > b.endedAt ? -1 : a.id < b.id ? 1 : -1))
				.slice(0, limit)
				.map(summaryOf);
			const complete = d.profile === 'off' || statuses.every((entry) => entry.answered);
			return json(response, 200, { traces, instances: statuses, complete });
		}

		if (rest.length === 2 && method === 'GET') {
			const failure = hooked(item);
			if (failure) return refuse(response, failure);
			const found = find(item, traceId);
			if (found.refusal) return refuse(response, found.refusal);
			return json(response, 200, traceOut(item, found.execution, url.searchParams.get('related') === 'true'));
		}

		if (rest.length === 4 && sub === 'states' && method === 'GET') {
			const read = readState(item, traceId, stateId, url.searchParams.get('parent') === 'true', identity);
			if (read.refusal) return refuse(response, read.refusal);
			return json(response, 200, read.body);
		}

		if (rest.length === 3 && sub === 'replay') {
			if (method !== 'POST') return problem(response, 405, 'Method not allowed');
			let body;
			try {
				body = await readJson(request);
			} catch (error) {
				return problem(response, 400, 'Invalid request', error.message);
			}
			const invalid = replayRefusal(body ?? {});
			if (invalid) return refuse(response, invalid);
			const corrected = body.set !== undefined || body.unset !== undefined || body.body !== undefined;
			if (corrected && !identity?.payloads) return access.forbidden(response, `${NEEDS_PAYLOADS}: corrections are made by someone who read the message`);
			const failure = hooked(item);
			if (failure) return refuse(response, failure);
			const found = find(item, traceId);
			if (found.refusal) return refuse(response, found.refusal);
			const states = new Set(relatedOf(item, found.execution).map((transition) => transition.state));
			const entry = states.has(body.state) ? d.states.get(body.state) : undefined;
			if (!entry) return problem(response, 404, 'State not found', `The trace has no state "${body.state}".`);
			if (body.from !== undefined && !graphOf(item).flows.find((flow) => flow.id === entry.transition.flow)?.steps.some((step) => step.id === body.from)) {
				return problem(response, 400, 'Invalid replay', `Flow ${entry.transition.flow} has no step "${body.from}".`, { field: 'from' });
			}
			const hash = hashOf(item, traceId, body);
			const user = identity?.user?.id ?? 'local';
			const item0 = plan(item, found.execution, entry, body);
			if (body.dryRun) {
				d.dryRuns.set(hash, { user, at: Date.now() });
				return json(response, 200, { dryRun: true, hash, item: item0 });
			}
			const dry = d.dryRuns.get(body.dryRunHash);
			if (body.dryRunHash !== hash || !dry || dry.user !== user || Date.now() - dry.at > DRY_RUN_MS) {
				return problem(response, 409, 'No matching dry run', 'A replay needs the hash of a dry run of the same request, made by you in the last 10 minutes.', { code: 'no-dry-run' });
			}
			if (entry.message.incomplete.length > 0) {
				return problem(response, 422, 'The message is not whole', `The history did not store ${entry.message.incomplete.join(', ')}.`, { code: 'incomplete' });
			}
			d.dryRuns.delete(hash);
			// Skipped: nothing runs, and the item says why.
			if (item0.skipped) return json(response, 200, { dryRun: false, hash, item: item0 });
			const { made, steps } = runReplay(item, found.execution, entry, body);
			const done = { ...item0, outcome: made.status === 'completed' ? 'completed' : made.status === 'handled' ? 'handled' : 'failed', newState: made.transitions[made.transitions.length - 1].state, steps, traceId: made.id };
			return json(response, 200, { dryRun: false, hash, item: done });
		}

		return problem(response, 404, 'Not found', `No route for ${method} ${url.pathname}.`);
	}

	// --- hooks ---------------------------------------------------------------------

	function hook(response, item, body) {
		const d = dataOf(item);
		const first = () => runningInstances(item)[0]?.id;
		const pick = (value) => (value === true ? first() : typeof value === 'string' ? value : undefined);
		if (body.expire !== undefined) {
			for (const execution of d.executions) if (body.expire === 'all' || execution.id === body.expire) execution.expired = true;
		}
		if (body.gone !== undefined) {
			const instance = pick(body.gone);
			if (instance) d.gone.add(instance);
		}
		if (Number.isInteger(body.timeout)) d.timeouts = Math.max(0, body.timeout);
		if (Number.isInteger(body.unavailable)) d.unavailable = Math.max(0, body.unavailable);
		if (body.slow !== undefined) {
			if (body.slow === false) d.slow.clear();
			else if (pick(body.slow)) d.slow.add(pick(body.slow));
		}
		if (body.unreachable !== undefined) {
			if (body.unreachable === false) d.unreachable.clear();
			else if (pick(body.unreachable)) d.unreachable.add(pick(body.unreachable));
		}
		let appended = [];
		if (Number.isInteger(body.append) && body.append > 0) appended = appendNew(item, Math.min(body.append, 50), body.status);
		if (body.gap && typeof body.gap === 'object') {
			const gap = { instance: typeof body.gap.instance === 'string' ? body.gap.instance : (first() ?? item.id), reason: ['replaced', 'behind'].includes(body.gap.reason) ? body.gap.reason : 'expired' };
			for (const stream of streams) if (stream.id === item.id) sendEvent(stream, 'trace.gap', gap);
		}
		if (Number.isInteger(body.live)) {
			clearInterval(d.liveTimer);
			d.liveTimer = body.live > 0 ? setInterval(() => appendNew(item, 1), Math.max(200, body.live)) : undefined;
		}
		const traces = d.executions
			.filter((execution) => !execution.expired)
			.map((execution) => ({ id: execution.id, status: execution.status, flow: execution.flow, messageId: execution.messageId, instance: execution.instance, replayed: execution.replayed }));
		return json(response, 200, { traces, appended: appended.map((execution) => execution.id) });
	}

	return {
		reset,
		seed,
		route,
		hook,
		tracingOf,
		readState,
		executeReplay,
		dryRunFor,
		failing,
		closeStreams,
		profileOf: (item) => dataOf(item).profile,
		close() {
			clearInterval(pinger);
			pinger = undefined;
			for (const entry of data.values()) clearInterval(entry.liveTimer);
			for (const stream of streams) stream.response.destroy();
			streams.clear();
		}
	};
}
