// Slice 3 of the mock Factory: the assistant, its conversations and change
// requests. The assistant is scripted: a few recognisable messages give
// deterministic turns, streamed with small delays (a text delta is written
// in two pieces, cut in the middle of its bytes, so that the page's parser
// meets a cut line and now and then a cut character):
//
//   "what is failing"     filters the tiles to `failed` and says which fail
//   "open orders intake"  opens the flow intake of orders
//   "deploy orders v2"    proposes deploying version 2 of orders (once there
//                         is one), with a full review: a diff, a validation
//                         with a warning, a test report with one failure, and
//                         capabilities with one new
//   "stop ticker"         proposes stopping ticker
//   "start ticker"        proposes starting ticker (once it is stopped), with its review
//   "scale pricing to 3"  proposes scaling pricing (any integration, any number) to 3
//                         instances, with the replicas from and to and the scaling in
//                         its review; for a singleton ("scale orders to 3": orders
//                         starts with a timer) or a number outside the bounds it says
//                         why and proposes nothing
//   "open orders intake slowly"  as "open orders intake", with 1.5 s before the directive
//   "... slowly"          any other message: 1.5 s before the answer starts
//   "deploy orders v2 without reports"  a review without validation and tests
//   "fail"                a tool call that fails, and a turn that ends in error
//   "show hostile markdown"  an answer full of markup that must stay text
//   anything else         a short answer in Markdown
//
// Approve and reject do what the contract says: a decision is stored as a
// note in the conversation, then told on /api/events (`change.updated`).
// The list of change requests and `change.updated` leave the review's diff
// out; the change request itself carries it, bounded (changed lines with 3
// lines of context, at most 2000 lines). `chat.updated` tells of every
// conversation made, deleted, starting or ending a turn, or given a note.
//
// Hooks (see server.mjs for the rest):
//
//   POST /__mock/assistant         {"available":false,"reason":"..."} or {"available":true}
//   POST /__mock/chat/drop-next    {"after":4,"linger":0} the next turn's stream drops after
//                                  that many events; the turn goes on and is stored whole,
//                                  `linger` milliseconds after the drop (it runs meanwhile)
//   POST /__mock/changes/stale-next  the next approval finds its change request stale

import { createHash } from 'node:crypto';

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const sha256 = (text) => createHash('sha256').update(text).digest('hex');

/** Splits text into pieces of a few words, as a model streams it. */
function pieces(text, words = 3) {
	const tokens = text.match(/\S+\s*|\s+/g) ?? [];
	const out = [];
	for (let index = 0; index < tokens.length; index += words) out.push(tokens.slice(index, index + words).join(''));
	return out;
}

const CONTEXT_KEYS = ['route', 'integration', 'flow', 'step', 'filter'];

/**
 * @param {object} env What the slice 3 routes need of the rest of the mock.
 */
export function createAssistant(env) {
	const { fleet, iso, json, problem, broadcast, readJson } = env;
	const turnDelayMs = env.turnDelayMs ?? 40;
	const pingMs = env.pingMs ?? 15_000;

	let available = true;
	let reason = '';
	/** @type {Map<string, any>} */
	const sessions = new Map();
	/** @type {Map<string, { change: any, assumed: { version: number, desiredState: string } }>} */
	const changes = new Map();
	let dropAfter;
	let dropLinger = 0;
	let staleNext = false;
	let counter = 0;
	const turns = new Set();

	const nextId = (prefix) => `${prefix}${(++counter).toString(36)}`;

	function reset() {
		for (const turn of turns) turn.cancelled = true;
		turns.clear();
		available = true;
		reason = '';
		sessions.clear();
		changes.clear();
		dropAfter = undefined;
		dropLinger = 0;
		staleNext = false;
	}

	function sessionOut(session) {
		const { messages: _messages, ...rest } = session;
		return { ...rest };
	}

	function detailOut(session) {
		return { ...sessionOut(session), messages: session.messages.map((message) => structuredClone(message)) };
	}

	/** Tells every page that a conversation changed. */
	function chatUpdated(session, deleted = false) {
		broadcast('chat.updated', deleted ? { ...sessionOut(session), deleted: true } : sessionOut(session));
	}

	/** A change request as the list and `change.updated` carry it: without the diff of its review. */
	function changeSummary(change) {
		const { diff: _diff, ...review } = change.review;
		return { ...change, review };
	}

	/** The diff of a review: the changed lines with 3 lines of context around each run, at most 2000 lines. */
	function boundedDiff(full) {
		const lines = full.lines;
		const keep = new Array(lines.length).fill(false);
		lines.forEach((line, index) => {
			if (line.op === 'equal') return;
			for (let near = Math.max(0, index - 3); near <= Math.min(lines.length - 1, index + 3); near++) keep[near] = true;
		});
		const kept = lines.filter((_, index) => keep[index]);
		const out = { ...full, lines: kept.slice(0, 2000) };
		if (kept.length > 2000) out.truncated = true;
		return out;
	}

	function noContent(response) {
		response.writeHead(204, { 'Cache-Control': 'no-store' });
		response.end();
	}

	// --- change requests -----------------------------------------------------

	function propose(session, item, kind, fields) {
		const assumed = { version: item.version, desiredState: item.desiredState, replicas: item.want };
		const change = {
			id: nextId('c'),
			integration: item.id,
			kind,
			status: 'pending',
			title: fields.title,
			rationale: fields.rationale,
			payloadHash: sha256(JSON.stringify({ kind, integration: item.id, version: fields.version, replicas: fields.replicas, assumed })),
			review: fields.review,
			sessionId: session.id,
			createdAt: iso()
		};
		if (fields.version !== undefined) change.version = fields.version;
		if (fields.replicas !== undefined) change.replicas = fields.replicas;
		changes.set(change.id, { change, assumed });
		broadcast('change.updated', changeSummary(change));
		return change;
	}

	function deployReview(item, number) {
		const from = env.deployedOf(item);
		const to = env.versionOf(item, number);
		const review = {
			state: item.state,
			fromVersion: item.version,
			toVersion: number,
			validation: {
				valid: true,
				diagnostics: [
					{
						severity: 'warning',
						code: 'deprecated-option',
						message: 'log: the option "level" is deprecated; write "severity"',
						flow: 'fulfil',
						step: 'done',
						option: 'level'
					}
				],
				checkedAt: iso()
			},
			tests: {
				total: 3,
				passed: 2,
				failed: 1,
				results: [
					{ name: 'an order is made every tick', flow: 'intake', passed: true },
					{ name: 'large orders go to review', flow: 'intake', passed: true },
					{
						name: 'price rounds to cents',
						flow: 'price',
						passed: false,
						failures: ['expected body.total to be "42.00", got "42"']
					}
				]
			},
			capabilities: [
				{ flow: 'fulfil', step: 'done', kind: 'fs.write', target: '/var/log/orders.log' },
				{ flow: 'fulfil', step: 'ask-price', kind: 'net.connect', target: 'api.example.com:443' }
			],
			capabilitiesAdded: [{ flow: 'fulfil', step: 'ask-price', kind: 'net.connect', target: 'api.example.com:443' }]
		};
		if (from && to && from.canonical !== to.canonical) {
			const full = { from: String(from.number), to: String(to.number), ...env.lineDiff(from.canonical, to.canonical) };
			if (from.graph && to.graph) full.changes = env.changesOf(from.graph, to.graph);
			review.diff = boundedDiff(full);
		}
		return review;
	}

	function note(sessionId, text) {
		const session = sessions.get(sessionId);
		if (!session) return;
		session.messages.push({ id: nextId('n'), role: 'note', createdAt: iso(), text });
		session.updatedAt = iso();
		chatUpdated(session);
	}

	/** Decides a change request: its status, when, what happened; told on the stream and in its conversation. */
	function decide(entry, status, outcome, noteText) {
		const { change } = entry;
		change.status = status;
		change.decidedAt = iso();
		if (outcome) change.outcome = outcome;
		// The note first: a page that hears of the decision finds it stored.
		if (change.sessionId) note(change.sessionId, noteText);
		broadcast('change.updated', changeSummary(change));
	}

	function execute(entry) {
		const { change } = entry;
		const item = fleet.get(change.integration);
		if (!item) return { ok: false, outcome: `There is no integration "${change.integration}" any more.` };
		if (change.kind === 'deploy') {
			if (!env.versionOf(item, change.version)) return { ok: false, outcome: `${item.name} has no version ${change.version}.` };
			env.deploy(item, change.version);
			return { ok: true, outcome: `Deployed v${change.version} of ${item.name}.` };
		}
		if (change.kind === 'stop') {
			env.stop(item);
			return { ok: true, outcome: `Stopped ${item.name}.` };
		}
		if (change.kind === 'scale') {
			const refused = env.scale(item, change.replicas);
			if (refused) return { ok: false, outcome: `${refused.title}: ${refused.detail}` };
			return { ok: true, outcome: `${item.name} runs ${change.replicas} ${change.replicas === 1 ? 'instance' : 'instances'} now.` };
		}
		env.play(item);
		return { ok: true, outcome: `Started ${item.name}.` };
	}

	function movedOn(entry) {
		const item = fleet.get(entry.change.integration);
		if (!item) return 'it is gone';
		if (item.version !== entry.assumed.version) return `v${item.version} is deployed now, not v${entry.assumed.version}`;
		if (item.desiredState !== entry.assumed.desiredState) return `it is ${item.desiredState} now, not ${entry.assumed.desiredState}`;
		if (entry.change.kind === 'scale' && item.want !== entry.assumed.replicas) {
			return `it is set to ${item.want} instances now, not ${entry.assumed.replicas}`;
		}
		return undefined;
	}

	async function changeRoutes(request, response, url, parts, method) {
		const [, id, action] = parts;
		if (parts.length === 1 && method === 'GET') {
			const status = url.searchParams.get('status');
			const integration = url.searchParams.get('integration');
			const list = [...changes.values()]
				.map((entry) => entry.change)
				.filter((change) => (!status || change.status === status) && (!integration || change.integration === integration))
				.sort((a, b) => (a.createdAt < b.createdAt ? 1 : a.createdAt > b.createdAt ? -1 : a.id < b.id ? 1 : -1))
				.slice(0, 200)
				.map(changeSummary);
			return json(response, 200, { changes: list });
		}
		const entry = id ? changes.get(id) : undefined;
		if (!entry) return problem(response, 404, 'Change request not found', `There is no change request "${id}".`);
		const { change } = entry;
		if (parts.length === 2 && method === 'GET') return json(response, 200, change);
		if (parts.length !== 3 || method !== 'POST' || (action !== 'approve' && action !== 'reject')) {
			return problem(response, 404, 'Not found', `No route for ${method} ${url.pathname}.`);
		}

		let body;
		try {
			body = await readJson(request);
		} catch (error) {
			return problem(response, 400, 'Invalid request', error.message);
		}
		if (change.status !== 'pending') {
			return problem(response, 409, 'The change request is not pending', `It was ${change.status} at ${change.decidedAt}.`);
		}

		if (action === 'reject') {
			if (body.reason !== undefined && (typeof body.reason !== 'string' || body.reason.length > 500)) {
				return problem(response, 400, 'Invalid reason', 'reason is text of at most 500 characters.');
			}
			const why = body.reason?.trim();
			decide(entry, 'rejected', why ? `Rejected: ${why}` : 'Rejected.', `Rejected: ${change.title}.${why ? ` Reason: ${why}` : ''}`);
			return json(response, 200, change);
		}

		if (typeof body.payloadHash !== 'string') return problem(response, 400, 'Invalid request', 'payloadHash is required.');
		const moved = staleNext ? 'it moved on since it was proposed' : movedOn(entry);
		staleNext = false;
		if (moved) {
			const item = fleet.get(change.integration);
			const outcome = `Not executed: ${item?.name ?? change.integration} changed since it was proposed (${moved}).`;
			decide(entry, 'stale', outcome, `Not executed, stale: ${change.title}. ${outcome}`);
			return problem(response, 409, 'The change request is stale', outcome);
		}
		if (body.payloadHash !== change.payloadHash) {
			return problem(response, 409, 'The payload hash does not match', 'What was shown is not what would be executed.');
		}
		const done = execute(entry);
		decide(
			entry,
			done.ok ? 'executed' : 'failed',
			done.outcome,
			done.ok ? `Approved and executed: ${change.title}. ${done.outcome}` : `Approved, but it failed: ${change.title}. ${done.outcome}`
		);
		return json(response, 200, change);
	}

	// --- the scripted turn ---------------------------------------------------

	async function runTurn(request, response, session, text) {
		const turn = { connected: true, cancelled: false, sent: 0, dropAfter: dropAfter ?? Infinity, linger: dropLinger };
		dropAfter = undefined;
		dropLinger = 0;
		turns.add(turn);
		session.running = true;
		chatUpdated(session);
		response.writeHead(200, {
			'Content-Type': 'text/event-stream',
			'Cache-Control': 'no-store',
			Connection: 'keep-alive',
			'X-Accel-Buffering': 'no'
		});
		// The page went away: the turn goes on and is stored.
		response.on('close', () => {
			turn.connected = false;
		});

		const message = { id: nextId('m'), role: 'assistant', createdAt: iso(), text: '', toolCalls: [] };
		session.messages.push(message);

		const pause = (ms) => (turn.connected ? sleep(ms) : Promise.resolve());
		async function emit(event, data, split = false) {
			if (!turn.connected || turn.cancelled) return;
			if (turn.sent >= turn.dropAfter) {
				turn.connected = false;
				response.destroy();
				// The turn runs on in the Factory a while before it is done.
				if (turn.linger > 0) await sleep(turn.linger);
				return;
			}
			turn.sent++;
			const bytes = Buffer.from(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`);
			if (split) {
				const cut = Math.floor(bytes.length / 2);
				response.write(bytes.subarray(0, cut));
				await pause(5);
				if (!turn.connected) return;
				response.write(bytes.subarray(cut));
			} else {
				response.write(bytes);
			}
			await pause(turnDelayMs);
		}

		const pinger = setInterval(() => void emit('ping', { at: iso() }), pingMs);

		const say = async (words) => {
			for (const piece of pieces(words)) {
				message.text += piece;
				await emit('text.delta', { at: iso(), text: piece }, true);
			}
		};

		const tool = async (name, tier, start, end, during) => {
			const call = { id: nextId('t'), name, tier, summary: start };
			message.toolCalls.push({ ...call });
			const began = Date.now();
			await emit('tool.start', { at: iso(), tool: call });
			const extra = (await during?.()) ?? {};
			const done = { ...call, summary: end.summary, ok: end.ok, durationMs: Math.max(1, Date.now() - began), ...extra };
			if (end.error) done.error = end.error;
			message.toolCalls = message.toolCalls.map((candidate) => (candidate.id === call.id ? done : candidate));
			await emit('tool.end', { at: iso(), tool: done });
		};

		const finish = async (stopReason = 'end', error) => {
			if (message.toolCalls.length === 0) delete message.toolCalls;
			message.stopReason = stopReason;
			if (stopReason === 'error' && error) message.error = error;
			const usage = { inputTokens: 1200 + session.messages.length * 40, outputTokens: Math.max(1, Math.ceil(message.text.length / 4)) };
			session.tokensUsed += usage.inputTokens + usage.outputTokens;
			session.running = false;
			session.updatedAt = iso();
			chatUpdated(session);
			const end = { at: iso(), messageId: message.id, stopReason, usage };
			if (error) end.error = error;
			await emit('turn.end', end);
		};

		try {
			await emit('turn.start', { at: iso(), messageId: message.id });
			await script(text.toLowerCase().trim(), session, { say, tool, finish, emit });
		} catch (error) {
			if (session.running) await finish('error', `The mock failed: ${error?.message ?? error}`);
		} finally {
			clearInterval(pinger);
			session.running = false;
			turns.delete(turn);
			if (turn.connected) response.end();
		}
	}

	async function script(text, session, { say, tool, finish, emit }) {
		const directive = (value) => emit('ui.directive', { at: iso(), directive: value });
		// "... slowly": a turn that takes a moment before it says anything
		// ("open orders intake slowly" waits before its directive instead).
		if (text.includes('slowly') && !text.includes('open orders intake')) await sleep(1500);

		if (text.includes('what is failing') || text.includes("what's failing")) {
			const all = [...fleet.values()];
			const failed = all.filter((item) => item.state === 'failed');
			const degraded = all.filter((item) => item.state === 'degraded');
			await tool('fleet_list', 'read', 'Listing the integrations', {
				ok: true,
				summary: `Listed ${all.length} integrations: ${failed.length} failed, ${degraded.length} degraded`
			});
			await tool('ui_filter_tiles', 'ui', 'Filtering the tiles', { ok: true, summary: 'Showed only failed integrations' }, () =>
				directive({ action: 'filterTiles', filter: { states: ['failed'] } })
			);
			if (failed.length === 0) {
				await say('Nothing is failing right now. I filtered the tiles to failed ones, so the grid is empty.');
			} else {
				const lines = failed.map((item) => `- **${item.name}** (\`${item.id}\`): ${item.reason ?? 'no reason given'}`);
				await say(
					`${failed.length === 1 ? 'One integration is' : `${failed.length} integrations are`} failing:\n\n${lines.join('\n')}\n\n` +
						`I filtered the tiles to show only those. ${degraded.length > 0 ? `${degraded.map((item) => item.name).join(', ')} is degraded, not failed.` : ''}`.trim()
				);
			}
			return finish();
		}

		if (text.includes('open orders intake')) {
			const orders = fleet.get('orders');
			if (!orders) {
				await say('There is no integration `orders`.');
				return finish();
			}
			await tool('ui_open', 'ui', 'Opening a flow', { ok: true, summary: 'Opened the flow intake of Orders intake' }, async () => {
				if (text.includes('slowly')) await sleep(1500);
				await directive({ action: 'open', integration: 'orders', flow: 'intake' });
			});
			await say('I opened the flow **intake** of Orders intake. Its timer `tick` makes an order, and `by-amount` sends large ones to review.');
			return finish();
		}

		if (text.includes('deploy orders v2')) {
			const orders = fleet.get('orders');
			if (!orders || !env.versionOf(orders, 2)) {
				await tool('integration_get', 'read', 'Reading orders', { ok: true, summary: 'Read Orders intake: only version 1' });
				await say('Orders intake has **no version 2** yet. Save one in the design view first, then ask again.');
				return finish();
			}
			if (orders.version === 2) {
				await say('Version 2 of Orders intake is deployed already. There is nothing to propose.');
				return finish();
			}
			const review = deployReview(orders, 2);
			// "... without reports": the workbench could not validate or test it.
			if (text.includes('without reports')) {
				delete review.validation;
				delete review.tests;
			}
			await tool('version_diff', 'read', 'Comparing versions', {
				ok: true,
				summary: `Compared v${orders.version} and v2 of orders: +${review.diff?.added ?? 0} −${review.diff?.removed ?? 0}`
			});
			await tool('dil_validate', 'read', 'Validating v2', { ok: true, summary: 'Validated orders v2: valid, 1 warning' });
			await tool('dil_test', 'read', 'Running the tests of v2', { ok: true, summary: 'Ran 3 tests of orders v2: 2 passed, 1 failed' });
			let proposed;
			await tool('deploy', 'mutate', 'Proposing a deploy', { ok: true, summary: 'Proposed deploying orders v2: waits for approval' }, async () => {
				proposed = propose(session, orders, 'deploy', {
					version: 2,
					title: `Deploy orders v2 (replaces v${orders.version})`,
					rationale:
						'Version 2 changes the period of the timer of intake. One test fails (price rounds to cents), ' +
						'and it adds a connection to api.example.com:443. I propose it so that you can decide; I did not deploy anything.',
					review
				});
				await emit('change.created', { at: iso(), change: proposed });
				return { changeId: proposed.id };
			});
			await say(
				'Version 2 of Orders intake validates, but **one test fails**: `price rounds to cents`. ' +
					'It also connects to a host the running version does not: `api.example.com:443`.\n\n' +
					'I proposed the deploy; it waits for your approval below.'
			);
			return finish();
		}

		if (text.includes('stop ticker')) {
			const ticker = fleet.get('ticker');
			if (!ticker) {
				await say('There is no integration `ticker`.');
				return finish();
			}
			if (ticker.desiredState === 'stopped') {
				await say('Ticker is stopped already.');
				return finish();
			}
			await tool('set_state', 'mutate', 'Proposing a stop', { ok: true, summary: 'Proposed stopping ticker: waits for approval' }, async () => {
				const proposed = propose(session, ticker, 'stop', {
					title: `Stop ${ticker.name}`,
					rationale: 'You asked to stop it. It only ticks; nothing waits on it.',
					review: { state: ticker.state, capabilities: [], capabilitiesAdded: [] }
				});
				await emit('change.created', { at: iso(), change: proposed });
				return { changeId: proposed.id };
			});
			await say('I proposed stopping **Ticker**. It keeps running until you approve.');
			return finish();
		}

		if (text.includes('start ticker')) {
			const ticker = fleet.get('ticker');
			if (!ticker || ticker.desiredState === 'running') {
				await say(ticker ? 'Ticker runs already.' : 'There is no integration `ticker`.');
				return finish();
			}
			await tool('set_state', 'mutate', 'Proposing a start', { ok: true, summary: 'Proposed starting ticker: waits for approval' }, async () => {
				const proposed = propose(session, ticker, 'play', {
					title: `Start ${ticker.name} (v${ticker.version})`,
					rationale: 'You asked to start it again. It runs the version that is deployed.',
					review: {
						state: ticker.state,
						toVersion: ticker.version,
						validation: { valid: true, diagnostics: [], checkedAt: iso() },
						capabilities: [{ flow: 'tick', step: 'log', kind: 'fs.write', target: '/var/log/ticker.log' }],
						capabilitiesAdded: []
					}
				});
				await emit('change.created', { at: iso(), change: proposed });
				return { changeId: proposed.id };
			});
			await say('I proposed starting **Ticker** again. It stays stopped until you approve.');
			return finish();
		}

		const scaleAsked = /\bscale\s+([a-z][a-z0-9-]*)\s+to\s+(\d+)\b/.exec(text);
		if (scaleAsked) {
			const [, id, number] = scaleAsked;
			const replicas = Number(number);
			const item = fleet.get(id);
			if (!item) {
				await say(`There is no integration \`${id}\`.`);
				return finish();
			}
			const scaling = { ...item.scaling };
			await tool('get_rollout', 'read', `Reading ${id}`, {
				ok: true,
				summary: `Read ${item.name}: ${item.want} wanted, ${item.replicas.ready} ready, ${scaling.class} ${scaling.minReplicas} to ${scaling.maxReplicas}`
			});
			if (scaling.class === 'singleton' && replicas > 1) {
				await say(`**${item.name}** is a singleton: ${scaling.reason}. Two instances would each fire, so I propose nothing.`);
				return finish();
			}
			if (replicas < scaling.minReplicas || replicas > scaling.maxReplicas) {
				await say(`${replicas} is outside the bounds of **${item.name}** (${scaling.minReplicas} to ${scaling.maxReplicas}). Change the bounds first.`);
				return finish();
			}
			if (replicas === item.want) {
				await say(`${item.name} is set to ${replicas} already. There is nothing to propose.`);
				return finish();
			}
			await tool('propose_scale', 'mutate', 'Proposing a scale', { ok: true, summary: `Proposed scaling ${id} to ${replicas}: waits for approval` }, async () => {
				const proposed = propose(session, item, 'scale', {
					replicas,
					title: `Scale ${item.name} to ${replicas} (from ${item.want})`,
					rationale: `You asked for ${replicas} instances. It is scalable up to ${scaling.maxReplicas}, and every instance takes its share of the messages.`,
					review: {
						state: item.state,
						fromReplicas: item.want,
						toReplicas: replicas,
						scaling,
						capabilities: [],
						capabilitiesAdded: []
					}
				});
				await emit('change.created', { at: iso(), change: proposed });
				return { changeId: proposed.id };
			});
			await say(`I proposed scaling **${item.name}** from ${item.want} to ${replicas} instances. Nothing changes until you approve.`);
			return finish();
		}

		if (text === 'fail') {
			await tool('errors_list', 'read', 'Reading the errors', {
				ok: false,
				summary: 'Could not read the errors',
				error: 'the store did not answer within 5 s'
			});
			await say('I could not read the errors, and then');
			return finish('error', "The model's API answered 500 Internal Server Error.");
		}

		if (text.includes('hostile')) {
			await say(
				'Here is what the runtime said: <img src=x onerror="window.__pwned=1"> and <script>window.__pwned=1</script>.\n\n' +
					'[click me](javascript:window.__pwned=1) or [this one](data:text/html,<b>x</b>), but [the fleet](/) is fine.\n\n' +
					'**bold <b>not bold</b>** and *nested **emphasis** here*.\n\n' +
					'```\n<iframe src="https://evil.example"></iframe>\nunclosed fence'
			);
			return finish();
		}

		await say(
			'I am the **mock assistant**. I answer a few requests:\n\n' +
				'- `what is failing`\n- `open orders intake`\n- `deploy orders v2`\n- `stop ticker`\n- `scale pricing to 3`\n- `fail`\n\n' +
				`Everything else gets this answer — “${text.slice(0, 80)}” included.`
		);
		return finish();
	}

	// --- conversations -------------------------------------------------------

	async function chatRoutes(request, response, url, parts, method) {
		const [, what, id, sub] = parts;
		if (what !== 'sessions') return problem(response, 404, 'Not found', `No route for ${url.pathname}.`);

		if (parts.length === 2) {
			if (method === 'GET') {
				const list = [...sessions.values()]
					.sort((a, b) => (a.updatedAt < b.updatedAt ? 1 : a.updatedAt > b.updatedAt ? -1 : a.id < b.id ? 1 : -1))
					.slice(0, 100)
					.map(sessionOut);
				return json(response, 200, { sessions: list });
			}
			if (method === 'POST') {
				const at = iso();
				const session = { id: nextId('s'), title: '', createdAt: at, updatedAt: at, running: false, tokensUsed: 0, tokenBudget: 200_000, messages: [] };
				sessions.set(session.id, session);
				chatUpdated(session);
				return json(response, 201, sessionOut(session));
			}
			return problem(response, 405, 'Method not allowed');
		}

		const session = sessions.get(id);
		if (!session) return problem(response, 404, 'Conversation not found', `There is no conversation "${id}".`);

		if (parts.length === 3) {
			if (method === 'GET') return json(response, 200, detailOut(session));
			if (method === 'DELETE') {
				sessions.delete(id);
				chatUpdated(session, true);
				return noContent(response);
			}
			return problem(response, 405, 'Method not allowed');
		}

		if (parts.length === 4 && sub === 'messages' && method === 'POST') {
			let body;
			try {
				body = await readJson(request);
			} catch (error) {
				return problem(response, 400, 'Invalid request', error.message);
			}
			if (typeof body.text !== 'string' || body.text.length < 1 || body.text.length > 20_000) {
				return problem(response, 400, 'Invalid message', 'text is 1 to 20000 characters.');
			}
			if (!available) return problem(response, 503, 'The assistant is not available', reason || 'The mock was told so.');
			if (session.running) return problem(response, 409, 'A turn is running', 'Wait for the turn of this conversation to end.');
			if (session.tokensUsed >= session.tokenBudget) {
				return problem(response, 429, 'The token budget is used', `This conversation used ${session.tokensUsed} of ${session.tokenBudget} tokens.`);
			}
			const user = { id: nextId('m'), role: 'user', createdAt: iso(), text: body.text };
			if (body.context && typeof body.context === 'object') {
				const context = {};
				for (const key of CONTEXT_KEYS) if (body.context[key] !== undefined) context[key] = body.context[key];
				user.context = context;
			}
			session.messages.push(user);
			if (!session.title) session.title = body.text.trim().slice(0, 80);
			session.updatedAt = iso();
			return runTurn(request, response, session, body.text);
		}
		return problem(response, 404, 'Not found', `No route for ${method} ${url.pathname}.`);
	}

	return {
		reset,

		/** Answers a slice 3 route; `parts` is the path after /api. */
		route(request, response, url, parts, method) {
			const [resource] = parts;
			if (resource === 'assistant' && parts.length === 1 && method === 'GET') {
				return json(response, 200, available ? { available: true, model: 'mock-assistant' } : { available: false, reason });
			}
			if (resource === 'chat') return chatRoutes(request, response, url, parts, method);
			if (resource === 'changes') return changeRoutes(request, response, url, parts, method);
			return problem(response, 404, 'Not found', `No route for ${url.pathname}.`);
		},

		/** Answers a slice 3 hook, or undefined when the path is not one. */
		hook(response, parts, method, body) {
			if (parts[0] === 'assistant' && method === 'POST') {
				available = body.available !== false;
				reason = available
					? ''
					: typeof body.reason === 'string'
						? body.reason
						: 'The Factory has no credentials for the model. Start it with ANTHROPIC_API_KEY set.';
				return json(response, 200, { available, reason });
			}
			if (parts[0] === 'chat' && parts[1] === 'drop-next' && method === 'POST') {
				dropAfter = Number.isInteger(body.after) && body.after > 0 ? body.after : 4;
				dropLinger = Number.isInteger(body.linger) && body.linger > 0 ? Math.min(body.linger, 10_000) : 0;
				return json(response, 200, { after: dropAfter, linger: dropLinger });
			}
			if (parts[0] === 'changes' && parts[1] === 'stale-next' && method === 'POST') {
				staleNext = true;
				return json(response, 200, { staleNext });
			}
			return undefined;
		},

		close() {
			for (const turn of turns) turn.cancelled = true;
		}
	};
}
