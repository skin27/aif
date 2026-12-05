// A small typed client over fetch. Paths, parameters and answers are read
// from the generated contract types, so a change of the contract that this
// client does not follow fails `npm run check`.

import type { paths } from './schema.d.ts';
import type { Problem } from './types.ts';

type Method = 'get' | 'post';

/** The JSON body that `method` on `Path` answers with `Status`. */
type Answer<Path extends keyof paths, M extends Method, Status extends number> =
	paths[Path] extends Record<
		M,
		{ responses: Record<Status, { content: { 'application/json': infer Body } }> }
	>
		? Body
		: never;

/** The paths on which `method` answers JSON with `Status`. */
type PathsAnswering<M extends Method, Status extends number> = {
	[Path in keyof paths]: Answer<Path, M, Status> extends never ? never : Path;
}[keyof paths];

type QueryOf<Path extends keyof paths> = paths[Path] extends {
	get: { parameters: { query?: infer Query } };
}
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
}

export interface Api {
	health(): Promise<Answer<'/api/health', 'get', 200>>;
	listIntegrations(): Promise<Answer<'/api/integrations', 'get', 200>>;
	getIntegration(id: string): Promise<Answer<'/api/integrations/{id}', 'get', 200>>;
	/**
	 * Play and Stop answer the summary as it is then, or `undefined` when the
	 * Factory accepted the command with a body that cannot be read: what
	 * follows arrives on the stream either way.
	 */
	play(id: string): Promise<Answer<'/api/integrations/{id}/play', 'post', 202> | undefined>;
	stop(id: string): Promise<Answer<'/api/integrations/{id}/stop', 'post', 202> | undefined>;
	stats(
		id: string,
		query?: QueryOf<'/api/integrations/{id}/stats'>,
		signal?: AbortSignal
	): Promise<Answer<'/api/integrations/{id}/stats', 'get', 200>>;
}

export type Fetch = (input: string, init?: RequestInit) => Promise<Response>;

export interface ApiOptions {
	/** How long Play or Stop may wait for an answer before it is a problem, in milliseconds. */
	commandTimeout?: number;
}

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

export function createApi(
	fetchFn: Fetch = (input, init) => fetch(input, init),
	options: ApiOptions = {}
): Api {
	const commandTimeout = options.commandTimeout ?? 15_000;

	async function call(
		method: 'GET' | 'POST',
		path: string,
		params: Record<string, string>,
		query: object = {},
		signal?: AbortSignal
	): Promise<Response> {
		const search = new URLSearchParams();
		for (const [key, value] of Object.entries(query)) {
			if (value !== undefined && value !== null) search.set(key, String(value));
		}
		const url = fill(path, params) + (search.size > 0 ? `?${search}` : '');

		let response: Response;
		try {
			response = await fetchFn(url, {
				method,
				headers: { Accept: 'application/json, application/problem+json' },
				signal
			});
		} catch (error) {
			if (isNamed(error, 'TimeoutError')) {
				throw new ApiError({
					title: 'The Factory did not answer in time',
					status: 0,
					detail: `No answer within ${Math.round(commandTimeout / 1000)} seconds. The command may still take effect.`
				});
			}
			if (isNamed(error, 'AbortError')) throw error;
			throw new ApiError({
				title: 'The Factory cannot be reached',
				status: 0,
				detail: error instanceof Error ? error.message : String(error)
			});
		}
		if (!response.ok) throw new ApiError(await problemOf(response));
		return response;
	}

	/** A query: its answer is needed, so an answer that is not JSON fails. */
	async function get<Path extends Read>(
		path: Path,
		params: Record<string, string> = {},
		query?: QueryOf<Path>,
		signal?: AbortSignal
	) {
		const response = await call('GET', path, params, query, signal);
		return (await response.json()) as Answer<Path, 'get', 200>;
	}

	/**
	 * A command: it may not hang for ever, and once it is accepted a body
	 * that cannot be read does not undo that.
	 */
	async function post<Path extends Command>(path: Path, params: Record<string, string>) {
		const response = await call('POST', path, params, {}, AbortSignal.timeout(commandTimeout));
		try {
			return JSON.parse(await response.text()) as Answer<Path, 'post', 202>;
		} catch {
			return undefined;
		}
	}

	return {
		health: () => get('/api/health'),
		listIntegrations: () => get('/api/integrations'),
		getIntegration: (id) => get('/api/integrations/{id}', { id }),
		play: (id) => post('/api/integrations/{id}/play', { id }),
		stop: (id) => post('/api/integrations/{id}/stop', { id }),
		stats: (id, query, signal) => get('/api/integrations/{id}/stats', { id }, query, signal)
	};
}
