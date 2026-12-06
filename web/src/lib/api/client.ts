// A small typed client over fetch. Paths, parameters, bodies and answers are
// read from the generated contract types, so a change of the contract that
// this client does not follow fails `npm run check`.

import type { components, paths } from './schema.d.ts';
import type { Problem } from './types.ts';

type Method = 'get' | 'post' | 'put' | 'delete';

/** The JSON body that `method` on `Path` answers with `Status`. */
type Answer<Path extends keyof paths, M extends Method, Status extends number> =
	paths[Path] extends Record<
		M,
		{ responses: Record<Status, { content: { 'application/json': infer Body } }> }
	>
		? Body
		: never;

/** The JSON body that `method` on `Path` takes. */
type BodyOf<Path extends keyof paths, M extends Method> = paths[Path] extends Record<
	M,
	{ requestBody: { content: { 'application/json': infer Body } } }
>
	? Body
	: never;

/** The paths on which `method` answers JSON with `Status`. */
type PathsAnswering<M extends Method, Status extends number> = {
	[Path in keyof paths]: Answer<Path, M, Status> extends never ? never : Path;
}[keyof paths];

type QueryOf<Path extends keyof paths, M extends Method = 'get'> = paths[Path] extends Record<
	M,
	{ parameters: { query?: infer Query } }
>
	? NonNullable<Query>
	: never;

type Read = PathsAnswering<'get', 200>;
type Command = PathsAnswering<'post', 202>;

/** A call the Factory refused or that never reached it. `problem` is what to show. */
export class ApiError extends Error {
	readonly problem: Problem;

	constructor(problem: Problem) {
		super(problem.detail ? `${problem.title}: ${problem.detail}` : problem.title);
		this.name = 'ApiError';
		this.problem = problem;
	}

	/** The HTTP status of the answer; 0 when there was none. */
	get status(): number {
		return this.problem.status;
	}
}

type IntegrationPath = '/api/integrations/{id}';
type P<Suffix extends string> = `${IntegrationPath}${Suffix}` & keyof paths;

export type DraftAnswer = Answer<P<'/draft'>, 'get', 200>;
export type VersionAnswer = Answer<P<'/versions/{version}'>, 'get', 200>;

export interface Api {
	health(): Promise<Answer<'/api/health', 'get', 200>>;
	listIntegrations(): Promise<Answer<'/api/integrations', 'get', 200>>;
	getIntegration(id: string): Promise<Answer<IntegrationPath, 'get', 200>>;
	/**
	 * Play and Stop answer the summary as it is then, or `undefined` when the
	 * Factory accepted the command with a body that cannot be read: what
	 * follows arrives on the stream either way.
	 */
	play(id: string): Promise<Answer<P<'/play'>, 'post', 202> | undefined>;
	stop(id: string): Promise<Answer<P<'/stop'>, 'post', 202> | undefined>;
	/**
	 * Sets how many instances should run. Answers the summary as it is then,
	 * or `undefined` when the answer cannot be read. A refusal (400
	 * `out-of-bounds`, 409 `singleton`) is thrown as an ApiError.
	 */
	scale(
		id: string,
		body: BodyOf<P<'/scale'>, 'post'>
	): Promise<Answer<P<'/scale'>, 'post', 202> | undefined>;
	/** Sets the bounds of scaling; answers the integration as it is then. */
	setScaling(id: string, body: BodyOf<P<'/scaling'>, 'put'>): Promise<Answer<P<'/scaling'>, 'put', 200>>;
	stats(
		id: string,
		query?: QueryOf<P<'/stats'>>,
		signal?: AbortSignal
	): Promise<Answer<P<'/stats'>, 'get', 200>>;

	listVersions(id: string): Promise<Answer<P<'/versions'>, 'get', 200>>;
	getVersion(id: string, version: number): Promise<VersionAnswer>;
	/**
	 * The draft, or `undefined` when there is none (a 404 with `code:
	 * no-draft`). Any other 404 is a missing integration, and is thrown.
	 */
	getDraft(id: string): Promise<DraftAnswer | undefined>;
	putDraft(id: string, body: BodyOf<P<'/draft'>, 'put'>): Promise<DraftAnswer>;
	editDraft(id: string, body: BodyOf<P<'/draft/edits'>, 'post'>): Promise<DraftAnswer>;
	saveDraft(
		id: string,
		body: BodyOf<P<'/draft/save'>, 'post'>
	): Promise<Answer<P<'/draft/save'>, 'post', 201>>;
	discardDraft(id: string): Promise<void>;
	deploy(
		id: string,
		body: BodyOf<P<'/deploy'>, 'post'>
	): Promise<Answer<P<'/deploy'>, 'post', 202> | undefined>;
	diff(id: string, query: QueryOf<P<'/diff'>>): Promise<Answer<P<'/diff'>, 'get', 200>>;
	listNotes(id: string): Promise<Answer<P<'/notes'>, 'get', 200>>;
	putNote(id: string, body: BodyOf<P<'/notes'>, 'put'>): Promise<Answer<P<'/notes'>, 'put', 200>>;
	deleteNote(id: string, query: QueryOf<P<'/notes'>, 'delete'>): Promise<void>;
	listCatalog(): Promise<Answer<'/api/catalog', 'get', 200>>;
	getCatalogEntry(name: string): Promise<Answer<'/api/catalog/{name}', 'get', 200>>;

	getAssistant(): Promise<Answer<'/api/assistant', 'get', 200>>;
	/** Conversations: one's own by default; `kind: sentinel` for the sentinel's runs; `user` for an admin. */
	listChatSessions(query?: QueryOf<'/api/chat/sessions'>): Promise<Answer<'/api/chat/sessions', 'get', 200>>;
	createChatSession(): Promise<Answer<'/api/chat/sessions', 'post', 201>>;
	getChatSession(sessionId: string): Promise<Answer<'/api/chat/sessions/{sessionId}', 'get', 200>>;
	deleteChatSession(sessionId: string): Promise<void>;
	/**
	 * Sends a message and answers the body of the turn's stream, once the
	 * Factory took the message (200). A refusal (409, 429, 503, ...) is
	 * thrown as an ApiError before any of the stream is read.
	 */
	sendChatMessage(
		sessionId: string,
		body: BodyOf<'/api/chat/sessions/{sessionId}/messages', 'post'>,
		signal?: AbortSignal
	): Promise<ReadableStream<Uint8Array>>;
	listChangeRequests(query?: QueryOf<'/api/changes'>): Promise<Answer<'/api/changes', 'get', 200>>;
	getChangeRequest(changeId: string): Promise<Answer<'/api/changes/{changeId}', 'get', 200>>;
	approveChangeRequest(
		changeId: string,
		body: BodyOf<'/api/changes/{changeId}/approve', 'post'>
	): Promise<Answer<'/api/changes/{changeId}/approve', 'post', 200>>;
	rejectChangeRequest(
		changeId: string,
		body: components['schemas']['RejectChange']
	): Promise<Answer<'/api/changes/{changeId}/reject', 'post', 200>>;

	/** Who the page is: the mode, the user and the roles. Never 401. */
	getSession(): Promise<Answer<'/api/session', 'get', 200>>;
	/** Ends the session: 204, or 503 when the Factory could not forget it. */
	logout(): Promise<void>;
	listTokens(query?: QueryOf<'/api/tokens'>): Promise<Answer<'/api/tokens', 'get', 200>>;
	/** Makes a token; the answer is the only one that carries its value. */
	createToken(body: BodyOf<'/api/tokens', 'post'>): Promise<Answer<'/api/tokens', 'post', 201>>;
	deleteToken(tokenId: string): Promise<void>;
	getSentinel(): Promise<Answer<'/api/sentinel', 'get', 200>>;
	setSentinel(body: BodyOf<'/api/sentinel', 'put'>): Promise<Answer<'/api/sentinel', 'put', 200>>;
	runSentinel(): Promise<Answer<'/api/sentinel/run', 'post', 202>>;

	/** Sets the trace profile; every runtime of the integration is restarted with it. */
	setTracing(id: string, body: BodyOf<P<'/tracing'>, 'put'>): Promise<Answer<P<'/tracing'>, 'put', 200>>;
	/** The executions that ended, newest first, merged over the instances. Transitions only. */
	listTraces(id: string, query?: QueryOf<P<'/traces'>>, signal?: AbortSignal): Promise<Answer<P<'/traces'>, 'get', 200>>;
	/** One execution with its transitions; with `related`, every execution of its message on its instance. */
	getTrace(
		id: string,
		traceId: string,
		query?: QueryOf<P<'/traces/{traceId}'>>,
		signal?: AbortSignal
	): Promise<Answer<P<'/traces/{traceId}'>, 'get', 200>>;
	/** The message at a state (and with `parent`, at its parent): needs access to payloads. */
	getTraceState(
		id: string,
		traceId: string,
		stateId: string,
		query?: QueryOf<P<'/traces/{traceId}/states/{stateId}'>>,
		signal?: AbortSignal
	): Promise<Answer<P<'/traces/{traceId}/states/{stateId}'>, 'get', 200>>;
	/** A dry run (`dryRun: true`) or, with the hash of one, a replay. */
	replayTrace(
		id: string,
		traceId: string,
		body: BodyOf<P<'/traces/{traceId}/replay'>, 'post'>
	): Promise<Answer<P<'/traces/{traceId}/replay'>, 'post', 200>>;
	/** Runs one message through a flow in the workbench's sandbox, not in a runtime. */
	runInSandbox(id: string, body: BodyOf<P<'/sandbox-runs'>, 'post'>): Promise<Answer<P<'/sandbox-runs'>, 'post', 200>>;
	/** Shares the message at a state with the assistant, in a conversation of one's own. */
	sharePayload(
		sessionId: string,
		body: BodyOf<'/api/chat/sessions/{sessionId}/shares', 'post'>
	): Promise<Answer<'/api/chat/sessions/{sessionId}/shares', 'post', 201>>;
}

/** The URL of the live stream of executions of an integration, with the filters it takes. */
export function traceEventsUrl(id: string, filter: { flow?: string; step?: string; status?: string } = {}): string {
	const search = new URLSearchParams();
	for (const key of ['flow', 'step', 'status'] as const) {
		const value = filter[key];
		if (value) search.set(key, value);
	}
	const query = search.toString();
	return `/api/integrations/${encodeURIComponent(id)}/trace-events${query ? `?${query}` : ''}`;
}

export type Fetch = (input: string, init?: RequestInit) => Promise<Response>;

export interface ApiOptions {
	/** How long Play or Stop may wait for an answer before it is a problem, in milliseconds. */
	commandTimeout?: number;
	/**
	 * How long a change of a draft, a save or a deploy may wait, in
	 * milliseconds. These go through the workbench, which validates.
	 */
	designTimeout?: number;
	/**
	 * Told of every 401: the session ended or was never there. The call is
	 * still refused with its ApiError.
	 */
	onUnauthenticated?: (problem: Problem) => void;
}

/** The largest document the Factory takes, in bytes of UTF-8. */
export const MAX_DOCUMENT_BYTES = 512 * 1024;

function isProblem(value: unknown): value is Problem {
	return (
		typeof value === 'object' &&
		value !== null &&
		typeof (value as Problem).title === 'string' &&
		typeof (value as Problem).status === 'number'
	);
}

/** The Problem of an error answer, or one made from the status when the body is not a Problem. */
async function problemOf(response: Response): Promise<Problem> {
	try {
		const body: unknown = await response.json();
		if (isProblem(body)) return body;
	} catch {
		// not JSON: a proxy or a gateway answered instead of the Factory
	}
	return {
		title: 'The Factory did not answer as expected',
		status: response.status,
		detail: `HTTP ${response.status}${response.statusText ? ' ' + response.statusText : ''}`
	};
}

/** Fills `{id}` and the like in a path of the contract. */
function fill(path: string, params: Record<string, string>): string {
	return path.replace(/\{(\w+)\}/g, (_, name: string) => encodeURIComponent(params[name] ?? ''));
}

function isNamed(error: unknown, name: string): boolean {
	return typeof error === 'object' && error !== null && (error as { name?: unknown }).name === name;
}

interface CallOptions {
	query?: object;
	body?: unknown;
	signal?: AbortSignal;
	/** For the message of a timeout. */
	timeout?: number;
	/** The Accept header; JSON by default. */
	accept?: string;
}

export function createApi(
	fetchFn: Fetch = (input, init) => fetch(input, init),
	options: ApiOptions = {}
): Api {
	const commandTimeout = options.commandTimeout ?? 15_000;
	const designTimeout = options.designTimeout ?? 60_000;

	async function call(
		method: 'GET' | 'POST' | 'PUT' | 'DELETE',
		path: string,
		params: Record<string, string>,
		{ query = {}, body, signal, timeout = commandTimeout, accept }: CallOptions = {}
	): Promise<Response> {
		const search = new URLSearchParams();
		for (const [key, value] of Object.entries(query)) {
			if (value !== undefined && value !== null) search.set(key, String(value));
		}
		const url = fill(path, params) + (search.size > 0 ? `?${search}` : '');
		const headers: Record<string, string> = { Accept: accept ?? 'application/json, application/problem+json' };
		if (body !== undefined) headers['Content-Type'] = 'application/json';

		let response: Response;
		try {
			response = await fetchFn(url, {
				method,
				headers,
				body: body === undefined ? undefined : JSON.stringify(body),
				signal
			});
		} catch (error) {
			if (isNamed(error, 'TimeoutError')) {
				throw new ApiError({
					title: 'The Factory did not answer in time',
					status: 0,
					detail: `No answer within ${Math.round(timeout / 1000)} seconds. The command may still take effect.`
				});
			}
			if (isNamed(error, 'AbortError')) throw error;
			throw new ApiError({
				title: 'The Factory cannot be reached',
				status: 0,
				detail: error instanceof Error ? error.message : String(error)
			});
		}
		if (!response.ok) {
			const problem = await problemOf(response);
			if (response.status === 401) options.onUnauthenticated?.(problem);
			throw new ApiError(problem);
		}
		return response;
	}

	/** A query: its answer is needed, so an answer that is not JSON fails. */
	async function get<Path extends Read>(
		path: Path,
		params: Record<string, string> = {},
		query?: QueryOf<Path>,
		signal?: AbortSignal
	) {
		const response = await call('GET', path, params, { query, signal });
		return (await response.json()) as Answer<Path, 'get', 200>;
	}

	/**
	 * A command: it may not hang for ever, and once it is accepted a body
	 * that cannot be read does not undo that.
	 */
	async function post<Path extends Command>(path: Path, params: Record<string, string>) {
		const response = await call('POST', path, params, {
			signal: AbortSignal.timeout(commandTimeout),
			timeout: commandTimeout
		});
		try {
			return JSON.parse(await response.text()) as Answer<Path, 'post', 202>;
		} catch {
			return undefined;
		}
	}

	/** A change through the workbench: its answer is the new state, so it must be JSON. */
	async function change<T>(
		method: 'POST' | 'PUT',
		path: keyof paths,
		params: Record<string, string>,
		body: unknown
	): Promise<T> {
		const response = await call(method, path, params, {
			body,
			signal: AbortSignal.timeout(designTimeout),
			timeout: designTimeout
		});
		return (await response.json()) as T;
	}

	async function remove(path: keyof paths, params: Record<string, string>, query?: object) {
		await call('DELETE', path, params, {
			query,
			signal: AbortSignal.timeout(designTimeout),
			timeout: designTimeout
		});
	}

	return {
		health: () => get('/api/health'),
		listIntegrations: () => get('/api/integrations'),
		getIntegration: (id) => get('/api/integrations/{id}', { id }),
		play: (id) => post('/api/integrations/{id}/play', { id }),
		stop: (id) => post('/api/integrations/{id}/stop', { id }),
		async scale(id, body) {
			const response = await call('POST', '/api/integrations/{id}/scale', { id }, {
				body,
				signal: AbortSignal.timeout(commandTimeout),
				timeout: commandTimeout
			});
			try {
				return JSON.parse(await response.text()) as Answer<P<'/scale'>, 'post', 202>;
			} catch {
				return undefined;
			}
		},
		async setScaling(id, body) {
			const response = await call('PUT', '/api/integrations/{id}/scaling', { id }, {
				body,
				signal: AbortSignal.timeout(commandTimeout),
				timeout: commandTimeout
			});
			return (await response.json()) as Answer<P<'/scaling'>, 'put', 200>;
		},
		stats: (id, query, signal) => get('/api/integrations/{id}/stats', { id }, query, signal),

		listVersions: (id) => get('/api/integrations/{id}/versions', { id }),
		getVersion: (id, version) =>
			get('/api/integrations/{id}/versions/{version}', { id, version: String(version) }),
		async getDraft(id) {
			try {
				return await get('/api/integrations/{id}/draft', { id });
			} catch (error) {
				if (error instanceof ApiError && error.status === 404 && error.problem.code === 'no-draft') return undefined;
				throw error;
			}
		},
		async putDraft(id, body) {
			// Refused before it is sent: the Factory would answer 413.
			const size = new TextEncoder().encode(body.source).length;
			if (size > MAX_DOCUMENT_BYTES) {
				throw new ApiError({
					title: 'The document is too large',
					status: 413,
					detail: `It is ${Math.ceil(size / 1024)} KiB; a document is at most 512 KiB.`
				});
			}
			return change('PUT', '/api/integrations/{id}/draft', { id }, body);
		},
		editDraft: (id, body) => change('POST', '/api/integrations/{id}/draft/edits', { id }, body),
		saveDraft: (id, body) => change('POST', '/api/integrations/{id}/draft/save', { id }, body),
		discardDraft: (id) => remove('/api/integrations/{id}/draft', { id }),
		async deploy(id, body) {
			const response = await call('POST', '/api/integrations/{id}/deploy', { id }, {
				body,
				signal: AbortSignal.timeout(designTimeout),
				timeout: designTimeout
			});
			try {
				return JSON.parse(await response.text()) as Answer<P<'/deploy'>, 'post', 202>;
			} catch {
				return undefined;
			}
		},
		diff: (id, query) => get('/api/integrations/{id}/diff', { id }, query),
		listNotes: (id) => get('/api/integrations/{id}/notes', { id }),
		putNote: (id, body) => change('PUT', '/api/integrations/{id}/notes', { id }, body),
		deleteNote: (id, query) => remove('/api/integrations/{id}/notes', { id }, query),
		listCatalog: () => get('/api/catalog'),
		getCatalogEntry: (name) => get('/api/catalog/{name}', { name }),

		getAssistant: () => get('/api/assistant'),
		listChatSessions: (query) => get('/api/chat/sessions', {}, query),
		async createChatSession() {
			const response = await call('POST', '/api/chat/sessions', {}, {
				signal: AbortSignal.timeout(commandTimeout),
				timeout: commandTimeout
			});
			return (await response.json()) as Answer<'/api/chat/sessions', 'post', 201>;
		},
		getChatSession: (sessionId) => get('/api/chat/sessions/{sessionId}', { sessionId }),
		deleteChatSession: (sessionId) => remove('/api/chat/sessions/{sessionId}', { sessionId }),
		async sendChatMessage(sessionId, body, signal) {
			// No timeout: a turn takes as long as it takes, and says that it lives with pings.
			const response = await call('POST', '/api/chat/sessions/{sessionId}/messages', { sessionId }, {
				body,
				signal,
				accept: 'text/event-stream, application/problem+json'
			});
			if (!response.body) {
				throw new ApiError({
					title: 'The Factory did not answer as expected',
					status: response.status,
					detail: 'The answer to the message has no body.'
				});
			}
			return response.body;
		},
		listChangeRequests: (query) => get('/api/changes', {}, query),
		getChangeRequest: (changeId) => get('/api/changes/{changeId}', { changeId }),
		approveChangeRequest: (changeId, body) =>
			change('POST', '/api/changes/{changeId}/approve', { changeId }, body),
		rejectChangeRequest: (changeId, body) => change('POST', '/api/changes/{changeId}/reject', { changeId }, body),

		getSession: () => get('/api/session'),
		async logout() {
			await call('POST', '/auth/logout', {}, { signal: AbortSignal.timeout(commandTimeout), timeout: commandTimeout });
		},
		listTokens: (query) => get('/api/tokens', {}, query),
		async createToken(body) {
			const response = await call('POST', '/api/tokens', {}, {
				body,
				signal: AbortSignal.timeout(commandTimeout),
				timeout: commandTimeout
			});
			return (await response.json()) as Answer<'/api/tokens', 'post', 201>;
		},
		deleteToken: (tokenId) => remove('/api/tokens/{tokenId}', { tokenId }),
		getSentinel: () => get('/api/sentinel'),
		async setSentinel(body) {
			const response = await call('PUT', '/api/sentinel', {}, {
				body,
				signal: AbortSignal.timeout(commandTimeout),
				timeout: commandTimeout
			});
			return (await response.json()) as Answer<'/api/sentinel', 'put', 200>;
		},
		async runSentinel() {
			const response = await call('POST', '/api/sentinel/run', {}, {
				signal: AbortSignal.timeout(commandTimeout),
				timeout: commandTimeout
			});
			return (await response.json()) as Answer<'/api/sentinel/run', 'post', 202>;
		},

		async setTracing(id, body) {
			const response = await call('PUT', '/api/integrations/{id}/tracing', { id }, {
				body,
				signal: AbortSignal.timeout(commandTimeout),
				timeout: commandTimeout
			});
			return (await response.json()) as Answer<P<'/tracing'>, 'put', 200>;
		},
		listTraces: (id, query, signal) => get('/api/integrations/{id}/traces', { id }, query, signal),
		getTrace: (id, traceId, query, signal) => get('/api/integrations/{id}/traces/{traceId}', { id, traceId }, query, signal),
		getTraceState: (id, traceId, stateId, query, signal) =>
			get('/api/integrations/{id}/traces/{traceId}/states/{stateId}', { id, traceId, stateId }, query, signal),
		async replayTrace(id, traceId, body) {
			// The outcome is waited for up to `timeoutMs` on the Factory: this waits a little longer.
			const timeout = (body.timeoutMs ?? 30_000) + commandTimeout;
			const response = await call('POST', '/api/integrations/{id}/traces/{traceId}/replay', { id, traceId }, {
				body,
				signal: AbortSignal.timeout(timeout),
				timeout
			});
			return (await response.json()) as Answer<P<'/traces/{traceId}/replay'>, 'post', 200>;
		},
		runInSandbox: (id, body) => change('POST', '/api/integrations/{id}/sandbox-runs', { id }, body),
		async sharePayload(sessionId, body) {
			const response = await call('POST', '/api/chat/sessions/{sessionId}/shares', { sessionId }, {
				body,
				signal: AbortSignal.timeout(commandTimeout),
				timeout: commandTimeout
			});
			return (await response.json()) as Answer<'/api/chat/sessions/{sessionId}/shares', 'post', 201>;
		}
	};
}
