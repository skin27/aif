import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client.ts';
import type { ChangeRequest, ChatEvent, ChatSession, ChatSessionDetail, UiDirective } from '../api/types.ts';
import { deferred } from '../testing.ts';
import { AssistantStore, type AssistantApi } from './assistant.svelte.ts';
import { ChangesStore } from './changes.svelte.ts';

const AT = '2026-12-06T10:00:00Z';
const utf8 = new TextEncoder();

function sessionOf(id: string, changes: Partial<ChatSession> = {}): ChatSession {
	return { id, title: '', createdAt: AT, updatedAt: AT, running: false, tokensUsed: 0, tokenBudget: 100_000, ...changes };
}

function detailOf(id: string, messages: ChatSessionDetail['messages'] = [], changes: Partial<ChatSession> = {}): ChatSessionDetail {
	return { ...sessionOf(id, changes), messages };
}

function sse(event: string, data: Partial<ChatEvent>): string {
	return `event: ${event}\ndata: ${JSON.stringify({ at: AT, ...data })}\n\n`;
}

/** A stream the test writes to by hand: text, a close, or a dropped connection. */
function handStream() {
	let controller!: ReadableStreamDefaultController<Uint8Array>;
	const stream = new ReadableStream<Uint8Array>({
		start(c) {
			controller = c;
		}
	});
	return {
		stream,
		write: (text: string) => controller.enqueue(utf8.encode(text)),
		writeBytes: (bytes: Uint8Array) => controller.enqueue(bytes),
		close: () => controller.close(),
		drop: () => controller.error(new TypeError('network error'))
	};
}

function changeOf(id: string, changes: Partial<ChangeRequest> = {}): ChangeRequest {
	return {
		id,
		integration: 'ticker',
		kind: 'stop',
		status: 'pending',
		title: 'Stop Ticker',
		payloadHash: `hash-${id}`,
		review: { state: 'running', capabilities: [], capabilitiesAdded: [] },
		createdAt: AT,
		sessionId: 's1',
		...changes
	};
}

function api(overrides: Partial<AssistantApi> = {}): AssistantApi {
	return {
		getAssistant: vi.fn(async () => ({ available: true, model: 'claude-opus-5-5' })),
		listChatSessions: vi.fn(async () => ({ sessions: [] })),
		createChatSession: vi.fn(async () => sessionOf('s1')),
		getChatSession: vi.fn(async (id: string) => detailOf(id)),
		deleteChatSession: vi.fn(async () => undefined),
		sendChatMessage: vi.fn(async () => handStream().stream),
		...overrides
	};
}

const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

afterEach(() => {
	vi.useRealTimers();
});

describe('the status', () => {
	it('says when the assistant is not available, and sends nothing then', async () => {
		const calls = api({ getAssistant: vi.fn(async () => ({ available: false, reason: 'Set ANTHROPIC_API_KEY.' })) });
		const store = new AssistantStore({ api: calls });
		await store.load();

		expect(store.available).toBe(false);
		expect(store.status?.reason).toBe('Set ANTHROPIC_API_KEY.');
		expect(calls.listChatSessions).not.toHaveBeenCalled();

		await store.send('hello');
		expect(calls.sendChatMessage).not.toHaveBeenCalled();
		expect(store.messages).toEqual([]);
	});

	it('opens the newest conversation on load', async () => {
		const calls = api({
			listChatSessions: vi.fn(async () => ({ sessions: [sessionOf('new'), sessionOf('old')] })),
			getChatSession: vi.fn(async (id: string) =>
				detailOf(id, [{ id: 'm1', role: 'user', createdAt: AT, text: 'hi' }])
			)
		});
		const store = new AssistantStore({ api: calls });
		await store.load();

		expect(store.session?.id).toBe('new');
		expect(store.messages.map((message) => message.text)).toEqual(['hi']);
	});
});

describe('a turn', () => {
	it('makes the conversation with its first message, sends the context, and applies the events in order', async () => {
		const hand = handStream();
		const directives: UiDirective[] = [];
		const calls = api({ sendChatMessage: vi.fn(async () => hand.stream) });
		const changes = new ChangesStore({
			listChangeRequests: vi.fn(),
			getChangeRequest: vi.fn(),
			approveChangeRequest: vi.fn(),
			rejectChangeRequest: vi.fn()
		});
		const store = new AssistantStore({
			api: calls,
			changes,
			directive: (directive) => {
				directives.push(directive);
			},
			context: () => ({ route: '/', filter: { states: ['failed'] } })
		});
		await store.load();

		const sending = store.send('  what is failing  ');
		await flush();
		expect(calls.createChatSession).toHaveBeenCalledTimes(1);
		expect(calls.sendChatMessage).toHaveBeenCalledWith('s1', {
			text: 'what is failing',
			context: { route: '/', filter: { states: ['failed'] } }
		});
		expect(store.running).toBe(true);
		expect(store.messages.map((message) => [message.role, message.text])).toEqual([['user', 'what is failing']]);

		hand.write(sse('turn.start', { messageId: 'a1' }));
		hand.write(sse('tool.start', { tool: { id: 't1', name: 'fleet_list', tier: 'read', summary: 'Listing' } as never }));
		hand.write(sse('text.delta', { text: 'Two ' }));
		await flush();
		const assistant = () => store.messages.find((message) => message.id === 'a1');
		expect(assistant()?.text).toBe('Two ');
		expect(assistant()?.toolCalls).toEqual([{ id: 't1', name: 'fleet_list', tier: 'read', summary: 'Listing' }]);

		hand.write(sse('tool.end', { tool: { id: 't1', name: 'fleet_list', tier: 'read', summary: 'Listed 6', ok: true, durationMs: 4 } }));
		hand.write(sse('ui.directive', { directive: { action: 'filterTiles', filter: { states: ['failed'] } } }));
		hand.write(sse('change.created', { change: changeOf('c1') }));
		// A piece cut inside a line and inside a character.
		const rest = utf8.encode(sse('text.delta', { text: 'fail → now' }));
		const cut = rest.indexOf(0xe2) + 1;
		hand.writeBytes(rest.slice(0, cut));
		await flush();
		hand.writeBytes(rest.slice(cut));
		hand.write(sse('turn.end', { messageId: 'a1', stopReason: 'end', usage: { inputTokens: 10, outputTokens: 5 } }));
		await sending;

		expect(store.running).toBe(false);
		expect(assistant()?.text).toBe('Two fail → now');
		expect(assistant()?.toolCalls?.[0]).toMatchObject({ summary: 'Listed 6', ok: true });
		expect(assistant()?.stopReason).toBe('end');
		expect(directives).toEqual([{ action: 'filterTiles', filter: { states: ['failed'] } }]);
		expect(changes.get('c1')?.status).toBe('pending');
		expect(store.changeIds(assistant()!)).toEqual(['c1']);
		expect(store.announcement).toBe('The assistant answered: Two fail → now');
		expect(store.interrupted).toBe(false);
	});

	it('runs one turn at a time: a second message while one runs is not sent', async () => {
		const hand = handStream();
		const calls = api({ sendChatMessage: vi.fn(async () => hand.stream) });
		const store = new AssistantStore({ api: calls });
		await store.load();

		const first = store.send('one');
		await flush();
		await store.send('two');
		expect(calls.sendChatMessage).toHaveBeenCalledTimes(1);

		hand.write(sse('turn.start', { messageId: 'a1' }) + sse('turn.end', { messageId: 'a1', stopReason: 'end' }));
		await first;
		expect(store.running).toBe(false);
	});

	it('shows a stop reason other than end, and the error of a failed turn', async () => {
		const hand = handStream();
		const store = new AssistantStore({ api: api({ sendChatMessage: vi.fn(async () => hand.stream) }) });
		await store.load();
		const sending = store.send('fail');
		await flush();
		hand.write(sse('turn.start', { messageId: 'a1' }) + sse('turn.end', { messageId: 'a1', stopReason: 'error', error: 'The model API answered 500' }));
		await sending;

		const message = store.messages.find((candidate) => candidate.id === 'a1')!;
		expect(message.stopReason).toBe('error');
		expect(store.errorOf(message)).toBe('The model API answered 500');
		expect(store.announcement).toContain('The turn failed.');
	});

	it('takes a last event that has no final newline', async () => {
		const hand = handStream();
		const store = new AssistantStore({ api: api({ sendChatMessage: vi.fn(async () => hand.stream) }) });
		await store.load();
		const sending = store.send('hi');
		await flush();
		hand.write(sse('turn.start', { messageId: 'a1' }) + 'event: turn.end\ndata: {"at":"2026-12-06T10:00:00Z","stopReason":"end"}');
		hand.close();
		await sending;

		expect(store.interrupted).toBe(false);
		expect(store.messages.at(-1)?.stopReason).toBe('end');
	});
});

describe('a refused message', () => {
	async function refused(status: number, title = 'Refused') {
		const calls = api({
			listChatSessions: vi.fn(async () => ({ sessions: [sessionOf('s1')] })),
			sendChatMessage: vi.fn(async () => {
				throw new ApiError({ status, title, detail: `detail ${status}` });
			})
		});
		const store = new AssistantStore({ api: calls });
		await store.load();
		await store.send('hello');
		return { store, calls };
	}

	it('409: a turn still runs; the message goes back into the box', async () => {
		const { store } = await refused(409);
		expect(store.problem).toMatchObject({ kind: 'busy', title: 'A turn of this conversation is still running' });
		expect(store.messages).toEqual([]);
		expect(store.input).toBe('hello');
		expect(store.running).toBe(false);
	});

	it('429: the budget is used', async () => {
		const { store } = await refused(429);
		expect(store.problem).toMatchObject({ kind: 'budget', title: 'This conversation used its token budget' });
		expect(store.input).toBe('hello');
	});

	it('503: not available, and the status is read again', async () => {
		const { store, calls } = await refused(503, 'Service Unavailable');
		expect(store.problem).toMatchObject({ kind: 'unavailable', detail: 'detail 503' });
		await flush();
		expect(calls.getAssistant).toHaveBeenCalledTimes(2);
	});
});

describe('a stream that drops', () => {
	it('reads the conversation again, shows what was stored, and says the stream was interrupted', async () => {
		const hand = handStream();
		const stored = detailOf('s1', [
			{ id: 'u1', role: 'user', createdAt: AT, text: 'hi' },
			{ id: 'a1', role: 'assistant', createdAt: AT, text: 'The whole answer.', stopReason: 'end' }
		]);
		const getChatSession = vi.fn(async () => stored);
		const store = new AssistantStore({
			api: api({ sendChatMessage: vi.fn(async () => hand.stream), getChatSession })
		});
		await store.load();
		const sending = store.send('hi');
		await flush();
		hand.write(sse('turn.start', { messageId: 'a1' }) + sse('text.delta', { text: 'The wh' }));
		await flush();
		hand.drop();
		await sending;

		expect(store.interrupted).toBe(true);
		expect(store.running).toBe(false);
		expect(getChatSession).toHaveBeenCalledWith('s1');
		expect(store.messages.map((message) => message.text)).toEqual(['hi', 'The whole answer.']);
	});

	it('follows the stored conversation while its turn still runs on the Factory', async () => {
		const hand = handStream();
		const running = detailOf('s1', [{ id: 'a1', role: 'assistant', createdAt: AT, text: 'Half' }], { running: true });
		const done = detailOf('s1', [{ id: 'a1', role: 'assistant', createdAt: AT, text: 'Half and the rest.', stopReason: 'end' }]);
		const getChatSession = vi.fn<AssistantApi['getChatSession']>().mockResolvedValueOnce(running).mockResolvedValue(done);
		const store = new AssistantStore({
			api: api({ sendChatMessage: vi.fn(async () => hand.stream), getChatSession }),
			pollMs: 1
		});
		await store.load();
		const sending = store.send('hi');
		await flush();
		hand.close(); // ended without turn.end
		await sending;

		expect(store.interrupted).toBe(true);
		expect(store.messages.at(-1)?.text).toBe('Half and the rest.');
		expect(getChatSession).toHaveBeenCalledTimes(2);
	});
});

describe('conversations', () => {
	it('picks an earlier one, starts a new one, and deletes one', async () => {
		const calls = api({
			listChatSessions: vi.fn(async () => ({ sessions: [sessionOf('b'), sessionOf('a')] })),
			getChatSession: vi.fn(async (id: string) => detailOf(id, [{ id: `m-${id}`, role: 'user', createdAt: AT, text: id }]))
		});
		const store = new AssistantStore({ api: calls });
		await store.load();
		expect(store.session?.id).toBe('b');

		await store.pick('a');
		expect(store.messages.map((message) => message.text)).toEqual(['a']);

		store.startNew();
		expect(store.session).toBeUndefined();
		expect(store.messages).toEqual([]);

		await store.pick('a');
		await store.remove('a');
		expect(calls.deleteChatSession).toHaveBeenCalledWith('a');
		expect(store.sessions.map((session) => session.id)).toEqual(['b']);
		expect(store.session).toBeUndefined();
	});

	it('an answer for a conversation that is no longer open is dropped', async () => {
		const slow = deferred<ChatSessionDetail>();
		const calls = api({
			getChatSession: vi.fn<AssistantApi['getChatSession']>().mockReturnValueOnce(slow.promise).mockResolvedValue(detailOf('b'))
		});
		const store = new AssistantStore({ api: calls });
		const first = store.pick('a');
		await store.pick('b');
		slow.resolve(detailOf('a'));
		await first;
		expect(store.session?.id).toBe('b');
	});

	it('reads the open conversation again when one of its change requests is decided', async () => {
		const calls = api({
			listChatSessions: vi.fn(async () => ({ sessions: [sessionOf('s1')] })),
			getChatSession: vi
				.fn<AssistantApi['getChatSession']>()
				.mockResolvedValueOnce(detailOf('s1'))
				.mockResolvedValue(detailOf('s1', [{ id: 'n1', role: 'note', createdAt: AT, text: 'Stop Ticker was executed.' }]))
		});
		const changes = new ChangesStore({
			listChangeRequests: vi.fn(),
			getChangeRequest: vi.fn(),
			approveChangeRequest: vi.fn(),
			rejectChangeRequest: vi.fn()
		});
		const store = new AssistantStore({ api: calls, changes });
		await store.load();
		changes.take(changeOf('c1'));
		changes.take(changeOf('c1', { status: 'executed', decidedAt: AT, outcome: 'Stopped.' }));
		await flush();

		expect(store.messages.map((message) => [message.role, message.text])).toEqual([['note', 'Stop Ticker was executed.']]);
	});
});
