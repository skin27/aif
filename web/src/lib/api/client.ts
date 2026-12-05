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
	play(id: string): Promise<Answer<'/api/integrations/{id}/play', 'post', 202>>;
	stop(id: string): Promise<Answer<'/api/integrations/{id}/stop', 'post', 202>>;
	stats(
		id: string,
		query?: QueryOf<'/api/integrations/{id}/stats'>,
		signal?: AbortSignal
	): Promise<Answer<'/api/integrations/{id}/stats', 'get', 200>>;
}

export type Fetch = (input: string, init?: RequestInit) => Promise<Response>;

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

function isAbort(error: unknown): boolean {
	return error instanceof Error && error.name === 'AbortError';
}

export function createApi(fetchFn: Fetch = (input, init) => fetch(input, init)): Api {
	async function call(
		method: 'GET' | 'POST',
		path: string,
		params: Record<string, string>,
		query: object = {},
		signal?: AbortSignal
	): Promise<unknown> {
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
			if (isAbort(error)) throw error;
			throw new ApiError({
				title: 'The Factory cannot be reached',
				status: 0,
				detail: error instanceof Error ? error.message : String(error)
			});
		}
		if (!response.ok) throw new ApiError(await problemOf(response));
		return response.json();
	}

	function get<Path extends Read>(
		path: Path,
		params: Record<string, string> = {},
		query?: QueryOf<Path>,
		signal?: AbortSignal
	) {
		return call('GET', path, params, query, signal) as Promise<Answer<Path, 'get', 200>>;
	}

	function post<Path extends Command>(path: Path, params: Record<string, string>) {
		return call('POST', path, params) as Promise<Answer<Path, 'post', 202>>;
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
