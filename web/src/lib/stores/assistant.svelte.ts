// AssistantStore owns the assistant as this page sees it: whether it can
// answer, the conversations, the one that is open with its messages, and the
// turn that is running. It is made once for the whole app, so a conversation
// and a running turn go on while the user moves between the tiles and the
// canvases.
//
// One turn at a time. A turn is the stream of the POST of a message; its
// events are applied in the order they arrive. A change request it proposes
// goes to ChangesStore.
//
// A UI directive is applied at once only while the page is still where the
// message was sent from (or where the turn's own directives took it) and
// nothing holds the user there: no modal dialog is open, and no navigation
// would ask about unsaved work. Otherwise it is kept with the message, and the
// page offers it as a button: the assistant never moves a user who went
// elsewhere, closes their dialog, or asks a question on their behalf.
//
// The fleet stream says when a conversation changed (`chat.updated`): a turn
// started or ended, a message was added, it was made or deleted. The store
// keeps its list current from it, and reads the open conversation again when
// it changed and no turn of this page is streaming it. That is how a turn is
// followed when it runs without a stream here: from another tab, or after its
// stream dropped (the turn runs on in the Factory and keeps what it says).
// While the Factory says a turn of the open conversation runs, no message can
// be sent to it.
//
// A payload is shared from the inspector of Trace mode: into the open
// conversation when it is the user's own, else into a new one; the dock
// opens on it. The Factory adds it as a message of role `share`.

import { ApiError, type Api } from '../api/client.ts';
import type {
	AssistantStatus,
	ChangeRequest,
	ChatContext,
	ChatEvent,
	ChatMessage,
	ChatSession,
	ChatSessionDetail,
	Problem,
	SharePayload,
	StopReason,
	ToolCall,
	UiDirective
} from '../api/types.ts';
import { plainText } from '../assistant/markdown.ts';
import { SseDecoder, type SseEvent } from '../assistant/sse.ts';

export type AssistantApi = Pick<
	Api,
	'getAssistant' | 'listChatSessions' | 'createChatSession' | 'getChatSession' | 'deleteChatSession' | 'sendChatMessage'
> &
	Partial<Pick<Api, 'sharePayload'>>;

/**
 * Why a message was not taken: `busy` (409, a turn of the conversation still
 * runs), `budget` (429, the conversation used its tokens), `unavailable`
 * (503), `other`.
 */
export type SendRefusal = 'busy' | 'budget' | 'unavailable' | 'other';

export interface SendProblem {
	kind: SendRefusal;
	title: string;
	detail?: string;
}

export interface RunningTurn {
	sessionId: string;
	/** The assistant's message, from `turn.start` on. */
	messageId?: string;
}

/** The part of ChangesStore the assistant feeds and listens to. */
export interface ChangeSink {
	take(change: ChangeRequest): void;
	onDecided(listener: (change: ChangeRequest) => void): () => void;
}

/** The part of FleetStore the assistant listens to. */
export interface ChatStream {
	subscribe(type: string, handler: (data: object) => void): () => void;
}

export interface AssistantOptions {
	api: AssistantApi;
	changes?: ChangeSink;
	/** Applies a UI directive as the user would. */
	directive?: (directive: UiDirective) => void | Promise<void>;
	/** The path of the page now. */
	where?: () => string;
	/** Whether something holds the user where they are for this directive (a modal dialog, unsaved work). */
	held?: (directive: UiDirective) => boolean;
	/** What the user looks at, sent with each message. */
	context?: () => ChatContext;
	/** Whether the dock starts open. */
	open?: boolean;
	now?: () => Date;
	/** The id of the user of the page, to tell their conversations from others'. */
	me?: () => string | undefined;
}

/**
 * Which conversations the list shows: `mine`, the page's user's; `everyone`,
 * every user's (an admin); `sentinel`, the sentinel's runs (any viewer).
 */
export type ConversationScope = 'mine' | 'everyone' | 'sentinel';

/** What a stop reason other than `end` means, in words. */
export const STOP_REASON: Record<Exclude<StopReason, 'end'>, string> = {
	budget: 'The conversation used its token budget.',
	limit: 'The turn made too many tool calls and was stopped.',
	refusal: 'The assistant declined to answer.',
	error: 'The turn failed.'
};

function problemOf(error: unknown, title: string): Problem {
	return error instanceof ApiError ? error.problem : { title, status: 0, detail: String(error) };
}

function refusalOf(problem: Problem): SendProblem {
	const { title, detail } = problem;
	switch (problem.status) {
		case 409:
			return { kind: 'busy', title: 'A turn of this conversation is still running', detail: detail ?? title };
		case 429:
			return {
				kind: 'budget',
				title: 'This conversation used its token budget',
				detail: 'Start a new conversation to go on.'
			};
		case 503:
			return { kind: 'unavailable', title: 'The assistant cannot answer now', detail: detail ?? title };
		default:
			return { kind: 'other', title, detail };
	}
}

function sessionOf(detail: ChatSession): ChatSession {
	const { messages: _messages, deleted: _deleted, ...session } = detail as ChatSessionDetail;
	return session;
}

function isSession(value: object): value is ChatSession {
	const session = value as Partial<ChatSession>;
	return typeof session.id === 'string' && typeof session.updatedAt === 'string';
}

const newestFirst = (a: ChatSession, b: ChatSession) => (a.updatedAt < b.updatedAt ? 1 : a.updatedAt > b.updatedAt ? -1 : 0);

export class AssistantStore {
	/** Whether the assistant can answer; undefined until the Factory said so. */
	status = $state.raw<AssistantStatus>();
	/** Why the status could not be read. */
	statusProblem = $state.raw<Problem>();
	/** The conversations, newest first. */
	sessions = $state.raw<ChatSession[]>([]);
	/** The open conversation; undefined for a new one, made with its first message. */
	session = $state.raw<ChatSession>();
	/** The messages shown: the open conversation's, and the running turn's. */
	messages = $state.raw<ChatMessage[]>([]);
	/** The turn this page streams; undefined when none is. */
	turn = $state.raw<RunningTurn>();
	/** Why the last message was not taken, or what else went wrong. */
	problem = $state.raw<SendProblem>();
	/** The stream of the last turn dropped: what is shown is what the Factory stored. */
	interrupted = $state(false);
	/** A conversation is being read. */
	loading = $state(false);
	/** What a screen reader is told: a finished answer, not every piece of it. */
	announcement = $state('');
	/** Whether the dock is open. */
	open = $state(true);
	/** The text in the message box, kept while the page changes. */
	input = $state('');
	/** Raised with every change of what is shown, for the view to follow. */
	revision = $state(0);
	/** Which conversations the list shows. */
	scope = $state<ConversationScope>('mine');

	#created = $state.raw<ReadonlyMap<string, readonly string[]>>(new Map());
	#deferred = $state.raw<ReadonlyMap<string, readonly UiDirective[]>>(new Map());

	readonly #api: AssistantApi;
	readonly #changes?: ChangeSink;
	readonly #directive?: (directive: UiDirective) => void | Promise<void>;
	readonly #where: () => string;
	readonly #held: (directive: UiDirective) => boolean;
	readonly #context?: () => ChatContext;
	readonly #now: () => Date;
	readonly #me: () => string | undefined;
	#directives: Promise<void> = Promise.resolve();
	/**
	 * Where the running turn means the page to be: where its message was sent,
	 * then where its own directives took it; empty once one was kept.
	 */
	#route = '';
	#local = 0;
	/** Raised whenever another conversation is opened or a message sent: a late answer for the old one is dropped. */
	#generation = 0;
	/** A read of the open conversation runs, and whether another was asked for meanwhile. */
	#reading = false;
	#readAgain = false;

	constructor(options: AssistantOptions) {
		this.#api = options.api;
		this.#changes = options.changes;
		this.#directive = options.directive;
		this.#where = options.where ?? (() => '/');
		this.#held = options.held ?? (() => false);
		this.#context = options.context;
		this.#now = options.now ?? (() => new Date());
		this.#me = options.me ?? (() => undefined);
		this.open = options.open ?? true;
		this.#changes?.onDecided((change) => this.#decided(change));
	}

	/** Whether the assistant can answer: undefined while unknown. */
	get available(): boolean | undefined {
		return this.status?.available;
	}

	/** Whether this page streams a turn. */
	get running(): boolean {
		return this.turn !== undefined;
	}

	/** Whether a turn of the open conversation runs, here or (as the Factory says) anywhere: nothing can be sent then. */
	get busy(): boolean {
		return this.turn !== undefined || this.session?.running === true;
	}

	/** The change requests a message proposed: from its tool calls, and as its turn created them. */
	changeIds(message: ChatMessage): string[] {
		const ids = new Set<string>();
		for (const call of message.toolCalls ?? []) if (call.changeId) ids.add(call.changeId);
		for (const id of this.#created.get(message.id) ?? []) ids.add(id);
		return [...ids];
	}

	/** The directives of a message that were not applied when they came: the page offers them. */
	deferredOf(message: ChatMessage): readonly UiDirective[] {
		return this.#deferred.get(message.id) ?? [];
	}

	/** Applies a directive that was kept, as the user asked by clicking it. */
	async applyDeferred(message: ChatMessage, directive: UiDirective): Promise<void> {
		await this.#directive?.(directive);
	}

	/** Listens to the fleet stream; answers a function that stops it. */
	connect(stream: ChatStream): () => void {
		const stops = [
			stream.subscribe('chat.updated', (data) => {
				if (isSession(data)) this.#updated(data);
			}),
			// A (re)connection: what changed meanwhile was not told.
			stream.subscribe('fleet.snapshot', () => {
				if (this.status?.available) void this.#resync();
			})
		];
		return () => stops.forEach((stop) => stop());
	}

	/** Reads the status and, when the assistant can answer, the conversations; opens the newest. */
	async load(): Promise<void> {
		await this.loadStatus();
		if (!this.available) return;
		await this.loadSessions();
		const newest = this.sessions[0];
		if (newest && !this.session && this.messages.length === 0 && !this.turn) await this.pick(newest.id);
	}

	async loadStatus(): Promise<void> {
		try {
			this.status = await this.#api.getAssistant();
			this.statusProblem = undefined;
		} catch (error) {
			this.statusProblem = problemOf(error, 'The status of the assistant cannot be read');
		}
	}

	async loadSessions(): Promise<void> {
		const scope = this.scope;
		try {
			const query = scope === 'sentinel' ? { kind: 'sentinel' as const } : scope === 'everyone' ? { user: '*' } : undefined;
			const { sessions } = await this.#api.listChatSessions(query);
			if (scope !== this.scope) return;
			this.sessions = sessions;
		} catch (error) {
			this.problem = { kind: 'other', ...problemOf(error, 'The conversations cannot be read') };
		}
	}

	/** Lists other conversations: one's own, everyone's (an admin), or the sentinel's runs. */
	async showScope(scope: ConversationScope): Promise<void> {
		if (this.scope === scope) return;
		this.scope = scope;
		this.sessions = [];
		await this.loadSessions();
	}

	/** Whether a conversation is the page's user's own (a conversation of before slice 6, with no owner, is). */
	own(session: ChatSession | undefined): boolean {
		if (!session || session.kind === 'sentinel') return false;
		const me = this.#me();
		return !session.owner || me === undefined || session.owner.id === me;
	}

	/** Whether a conversation belongs in the list as it is scoped now. */
	#inScope(session: ChatSession): boolean {
		if (this.scope === 'sentinel') return session.kind === 'sentinel';
		if (session.kind === 'sentinel') return false;
		return this.scope === 'everyone' || this.own(session);
	}

	/** Opens a conversation. Not while a turn streams here. */
	async pick(id: string): Promise<void> {
		if (this.turn) return;
		const generation = ++this.#generation;
		this.problem = undefined;
		this.interrupted = false;
		this.loading = true;
		try {
			const detail = await this.#api.getChatSession(id);
			if (generation !== this.#generation) return;
			this.#show(detail);
		} catch (error) {
			if (generation !== this.#generation) return;
			this.problem = { kind: 'other', ...problemOf(error, 'The conversation cannot be read') };
		} finally {
			if (generation === this.#generation) this.loading = false;
		}
	}

	/** Starts a new conversation: it is made on the Factory with its first message. */
	startNew(): void {
		if (this.turn) return;
		this.#generation++;
		this.session = undefined;
		this.messages = [];
		this.problem = undefined;
		this.interrupted = false;
		this.loading = false;
		this.revision++;
	}

	/** Deletes a conversation. Not while a turn streams here. */
	async remove(id: string): Promise<void> {
		if (this.turn) return;
		try {
			await this.#api.deleteChatSession(id);
		} catch (error) {
			const problem = problemOf(error, 'The conversation cannot be deleted');
			if (problem.status !== 404) {
				this.problem = { kind: 'other', ...problem };
				return;
			}
		}
		this.sessions = this.sessions.filter((session) => session.id !== id);
		if (this.session?.id === id) this.startNew();
	}

	/** A share is on its way. */
	sharing = $state(false);

	/**
	 * Shares the message at a state of a trace with the assistant: in the open
	 * conversation when it is the user's own, else in a new one, which is
	 * opened. Answers why it did not work, or `undefined` when it did.
	 */
	async share(payload: SharePayload): Promise<SendProblem | undefined> {
		const share = this.#api.sharePayload;
		if (!share) return { kind: 'other', title: 'Sharing is not offered here' };
		if (this.busy) return { kind: 'busy', title: 'A turn of the conversation is running', detail: 'Share it once the turn ended.' };
		if (this.sharing) return { kind: 'busy', title: 'A share is on its way' };
		this.sharing = true;
		try {
			let session = this.session && this.own(this.session) ? this.session : undefined;
			if (!session) {
				const created = await this.#api.createChatSession();
				this.#generation++;
				this.session = created;
				this.messages = [];
				this.problem = undefined;
				this.interrupted = false;
				this.#list(created);
				session = created;
			}
			const message = await share(session.id, payload);
			if (this.session?.id === session.id && !this.messages.some((known) => known.id === message.id)) {
				this.messages = [...this.messages, message];
			}
			this.open = true;
			this.announcement = `${message.text}. The assistant reads it at its next turn.`;
			this.revision++;
			return undefined;
		} catch (error) {
			const problem = problemOf(error, 'The payload could not be shared');
			if (problem.status === 409) return { kind: 'busy', title: 'A turn of the conversation is running', detail: 'Share it once the turn ended.' };
			return { kind: 'other', title: problem.title, detail: problem.detail };
		} finally {
			this.sharing = false;
		}
	}

	/** Sends a message and follows the turn to its end. */
	async send(raw: string): Promise<void> {
		const text = raw.trim();
		if (this.busy || !text || this.available === false) return;
		// Only the owner writes to a conversation; a sentinel run, nobody.
		if (this.session && !this.own(this.session)) return;
		const generation = ++this.#generation;
		this.problem = undefined;
		this.interrupted = false;
		const context = this.#context?.();
		const route = context?.route ?? this.#where();

		const local: ChatMessage = {
			id: `local-${++this.#local}`,
			role: 'user',
			createdAt: this.#now().toISOString(),
			text
		};
		if (context) local.context = context;
		this.messages = [...this.messages, local];
		this.input = '';
		this.revision++;

		let sessionId = this.session?.id ?? '';
		this.turn = { sessionId };
		this.#route = route;
		let stream: ReadableStream<Uint8Array>;
		try {
			if (!this.session) {
				const created = await this.#api.createChatSession();
				this.session = created;
				this.#list(created);
				sessionId = created.id;
				this.turn = { sessionId };
			}
			stream = await this.#api.sendChatMessage(sessionId, context ? { text, context } : { text });
		} catch (error) {
			// Not taken: the message goes back into the box, nothing is pretended.
			this.messages = this.messages.filter((message) => message.id !== local.id);
			if (!this.input) this.input = raw;
			this.turn = undefined;
			const problem = problemOf(error, 'The message could not be sent');
			this.problem = refusalOf(problem);
			this.revision++;
			if (problem.status === 503) void this.loadStatus();
			// A turn runs elsewhere: show it, and follow it until it ends.
			if (problem.status === 409 && sessionId) void this.#read(sessionId, generation);
			return;
		}

		const ended = await this.#stream(stream, sessionId);
		this.turn = undefined;
		this.revision++;
		if (generation !== this.#generation) return;
		if (ended) {
			await this.#refresh(sessionId, generation);
		} else {
			this.interrupted = true;
			await this.#read(sessionId, generation);
		}
	}

	/** Reads the stream to `turn.end`; answers whether it got there. */
	async #stream(stream: ReadableStream<Uint8Array>, sessionId: string): Promise<boolean> {
		const decoder = new SseDecoder();
		const reader = stream.getReader();
		try {
			for (;;) {
				const { done, value } = await reader.read();
				const events = done ? decoder.end() : decoder.push(value);
				for (const event of events) {
					if (this.#apply(event, sessionId)) {
						void reader.cancel().catch(() => {});
						return true;
					}
				}
				if (done) return false;
			}
		} catch {
			// The connection dropped.
			return false;
		}
	}

	/** Applies one event of the turn; answers true for `turn.end`. */
	#apply(event: SseEvent, sessionId: string): boolean {
		let data: ChatEvent;
		try {
			const parsed: unknown = JSON.parse(event.data);
			if (typeof parsed !== 'object' || parsed === null) return false;
			data = parsed as ChatEvent;
		} catch {
			return false;
		}
		switch (event.event) {
			case 'turn.start':
				if (this.turn) this.turn = { ...this.turn, sessionId, messageId: data.messageId };
				this.#assistantMessage(data);
				break;
			case 'text.delta':
				if (data.text) this.#update(data, (message) => ({ ...message, text: message.text + data.text }));
				break;
			case 'tool.start':
			case 'tool.end': {
				const tool = data.tool;
				if (!tool) break;
				this.#update(data, (message) => {
					const calls = message.toolCalls ?? [];
					const known = calls.some((call) => call.id === tool.id);
					const next: ToolCall[] = known ? calls.map((call) => (call.id === tool.id ? { ...call, ...tool } : call)) : [...calls, tool];
					return { ...message, toolCalls: next };
				});
				break;
			}
			case 'ui.directive':
				if (data.directive) this.#direct(this.#assistantMessage(data).id, data.directive);
				break;
			case 'change.created': {
				const change = data.change;
				if (!change) break;
				this.#changes?.take(change);
				const message = this.#assistantMessage(data);
				const ids = this.#created.get(message.id) ?? [];
				if (!ids.includes(change.id)) this.#created = new Map(this.#created).set(message.id, [...ids, change.id]);
				break;
			}
			case 'turn.end': {
				const stopReason = data.stopReason ?? 'end';
				const message = this.#update(data, (current) => {
					const next: ChatMessage = { ...current, stopReason };
					if (data.error) next.error = data.error;
					return next;
				});
				this.#announce(message);
				return true;
			}
			default:
				// `ping`, and events this page does not know.
				return false;
		}
		this.revision++;
		return false;
	}

	/**
	 * A directive of the running turn: applied at once while the page is where
	 * the turn means it to be and nothing holds the user there; else kept with
	 * its message, to be offered. One after the other, in their order.
	 */
	#direct(messageId: string, directive: UiDirective): void {
		const apply = this.#directive;
		this.#directives = this.#directives
			.then(async () => {
				if (apply && this.#route && this.#where() === this.#route && !this.#held(directive)) {
					await apply(directive);
					// Where it took the page is where the turn's next directive may act.
					this.#route = this.#where();
				} else {
					// Kept, and so is every later one of the turn: their order stays.
					this.#route = '';
					const kept = this.#deferred.get(messageId) ?? [];
					this.#deferred = new Map(this.#deferred).set(messageId, [...kept, directive]);
					this.revision++;
				}
			})
			.catch(() => {});
	}

	/** The assistant's message of the running turn, made when it is not there yet. */
	#assistantMessage(data: ChatEvent): ChatMessage {
		const id = data.messageId ?? this.turn?.messageId ?? `turn-${this.#local}`;
		const known = this.messages.find((message) => message.id === id);
		if (known) return known;
		const message: ChatMessage = { id, role: 'assistant', createdAt: data.at, text: '', toolCalls: [] };
		this.messages = [...this.messages, message];
		if (this.turn && !this.turn.messageId) this.turn = { ...this.turn, messageId: id };
		return message;
	}

	#update(data: ChatEvent, change: (message: ChatMessage) => ChatMessage): ChatMessage {
		const current = this.#assistantMessage(data);
		const next = change(current);
		this.messages = this.messages.map((message) => (message.id === current.id ? next : message));
		return next;
	}

	#announce(message: ChatMessage): void {
		const words = plainText(message.text.length > 4000 ? message.text.slice(0, 4000) : message.text);
		const short = words.length > 300 ? `${words.slice(0, 300)}…` : words;
		const parts = [short ? `The assistant answered: ${short}` : 'The assistant answered.'];
		if (message.stopReason && message.stopReason !== 'end') parts.push(STOP_REASON[message.stopReason]);
		this.announcement = parts.join(' ');
	}

	/** Puts a conversation in the list, or replaces it there; newest first. */
	#list(session: ChatSession): void {
		const clean = sessionOf(session);
		const others = this.sessions.filter((other) => other.id !== clean.id);
		this.sessions = this.#inScope(clean) ? [clean, ...others].sort(newestFirst) : others;
	}

	#show(detail: ChatSessionDetail): void {
		this.session = sessionOf(detail);
		this.messages = detail.messages;
		this.#list(detail);
		this.revision++;
	}

	/**
	 * After a turn that ended: the conversation's numbers and title from the
	 * Factory, and its messages when they hold what was streamed (a Factory
	 * that stores the turn a moment later would otherwise take it away).
	 */
	async #refresh(sessionId: string, generation: number): Promise<void> {
		let detail: ChatSessionDetail;
		try {
			detail = await this.#api.getChatSession(sessionId);
		} catch {
			return;
		}
		if (generation !== this.#generation || this.turn || this.session?.id !== sessionId) return;
		const stored = new Set(detail.messages.map((message) => message.id));
		const streamed = this.messages.filter((message) => message.role === 'assistant').every((message) => stored.has(message.id));
		if (streamed) this.#show(detail);
		else {
			this.session = sessionOf(detail);
			this.#list(detail);
		}
	}

	/** Reads the open conversation as the Factory stored it; `chat.updated` tells when to read it again. */
	async #read(sessionId: string, generation: number): Promise<void> {
		if (this.#reading) {
			this.#readAgain = true;
			return;
		}
		this.#reading = true;
		try {
			do {
				this.#readAgain = false;
				try {
					const detail = await this.#api.getChatSession(sessionId);
					if (generation !== this.#generation || this.turn || this.session?.id !== sessionId) return;
					this.#show(detail);
				} catch (error) {
					if (generation !== this.#generation) return;
					const problem = problemOf(error, 'The conversation cannot be read');
					if (problem.status === 404) {
						this.#gone(sessionId);
						return;
					}
					this.problem = { kind: 'other', title: 'The conversation cannot be read again', detail: problem.detail ?? problem.title };
				}
			} while (this.#readAgain);
		} finally {
			this.#reading = false;
		}
	}

	/** The Factory says a conversation changed. */
	#updated(session: ChatSession): void {
		if (session.deleted) {
			this.sessions = this.sessions.filter((other) => other.id !== session.id);
			if (this.session?.id === session.id && !this.turn) this.#gone(session.id);
			return;
		}
		this.#list(session);
		if (this.session?.id !== session.id || this.turn) return;
		this.session = sessionOf(session);
		void this.#read(session.id, this.#generation);
	}

	/** After a reconnect: the list, and the open conversation, as they are now. */
	async #resync(): Promise<void> {
		await this.loadSessions();
		const open = this.session;
		if (open && !this.turn) await this.#read(open.id, this.#generation);
	}

	#gone(sessionId: string): void {
		if (this.session?.id !== sessionId) return;
		this.startNew();
		this.problem = { kind: 'other', title: 'The conversation was deleted', detail: 'It was deleted elsewhere. This is a new one.' };
	}

	/** A change request of the open conversation was decided: its outcome note is stored, read it. */
	#decided(change: ChangeRequest): void {
		const open = this.session?.id;
		if (!open || change.sessionId !== open || this.turn) return;
		void this.#read(open, this.#generation);
	}
}
