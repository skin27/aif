// TokensStore owns the personal access tokens of the tokens page: the list
// (one's own, or for an admin another user's or everyone's), making one, and
// deleting one. A token's value is in the answer of its making only: the
// store keeps it until the page lets it go (`forget`), never in the list,
// and never reads it again.

import { ApiError, type Api } from '../api/client.ts';
import type { CreatedToken, Problem, Role, Token } from '../api/types.ts';

type TokensApi = Pick<Api, 'listTokens' | 'createToken' | 'deleteToken'>;

function problemOf(error: unknown, title: string): Problem {
	return error instanceof ApiError ? error.problem : { title, status: 0, detail: String(error) };
}

/** The most days a token may be made for. */
export const MOST_DAYS = 365;

/** A new token's fields as typed, and what is wrong with them. */
export interface TokenForm {
	value?: { name: string; roles: Role[]; expiresInDays: number };
	errors: { name?: string; days?: string };
}

/** Checks a new token as typed: a name of 1 to 100 characters, 1 to 365 days, a role. */
export function validateToken(name: string, role: Role | undefined, daysText: string): TokenForm {
	const errors: TokenForm['errors'] = {};
	const trimmed = name.trim();
	if (trimmed === '') errors.name = 'A name is required: say what the token is for.';
	else if (trimmed.length > 100) errors.name = 'A name is at most 100 characters.';
	const days = daysText.trim();
	if (!/^\d+$/.test(days) || Number(days) < 1 || Number(days) > MOST_DAYS) {
		errors.days = `Days is a whole number from 1 to ${MOST_DAYS}.`;
	}
	if (errors.name || errors.days || !role) return { errors };
	return { value: { name: trimmed, roles: [role], expiresInDays: Number(days) }, errors };
}

/** Whether a token has expired at `now`. */
export function expired(token: Pick<Token, 'expiresAt'>, now = new Date()): boolean {
	return Date.parse(token.expiresAt) <= now.getTime();
}

export class TokensStore {
	tokens = $state.raw<Token[]>([]);
	loaded = $state(false);
	/** Why the list could not be read. */
	problem = $state.raw<Problem>();
	/** Whose tokens are listed: `undefined` one's own, a user id, or `*` everyone's. */
	user = $state<string>();
	/** The token just made, with its value: shown once, until it is let go. */
	created = $state.raw<CreatedToken>();
	creating = $state(false);
	/** The token a delete is on its way for. */
	deleting = $state<string>();

	readonly #api: TokensApi;
	#generation = 0;

	constructor(api: TokensApi) {
		this.#api = api;
	}

	/** Reads the tokens of `user` (one's own when undefined). */
	async load(user: string | undefined = this.user): Promise<void> {
		const generation = ++this.#generation;
		// Another user's list: the value shown once goes, and never comes back.
		if (user !== this.user) this.created = undefined;
		this.user = user;
		try {
			const { tokens } = await this.#api.listTokens(user ? { user } : undefined);
			if (generation !== this.#generation) return;
			this.tokens = tokens;
			this.loaded = true;
			this.problem = undefined;
		} catch (error) {
			if (generation !== this.#generation) return;
			this.problem = problemOf(error, 'The tokens cannot be read');
		}
	}

	/** Makes a token of one's own. Answers the problem when it was refused. */
	async create(body: { name: string; roles: Role[]; expiresInDays: number }): Promise<Problem | undefined> {
		if (this.creating) return { title: 'A token is being made', status: 0 };
		this.creating = true;
		try {
			const made = await this.#api.createToken(body);
			this.created = made;
			// Listed without its value: the list never holds one.
			const { token: _value, ...listed } = made;
			// Listed when the list is the caller's: their own, or an admin's own id asked for by name.
			if (this.user === undefined || this.user === listed.user.id) {
				this.tokens = [listed, ...this.tokens.filter((token) => token.id !== listed.id)];
			}
			return undefined;
		} catch (error) {
			return problemOf(error, 'The token was not made');
		} finally {
			this.creating = false;
		}
	}

	/** Lets the value of the token just made go: it is never shown again. */
	forget(): void {
		this.created = undefined;
	}

	/** Deletes a token. Answers the problem when it did not work. */
	async revoke(id: string): Promise<Problem | undefined> {
		if (this.deleting) return { title: 'A token is being deleted', status: 0 };
		this.deleting = id;
		try {
			await this.#api.deleteToken(id);
		} catch (error) {
			const problem = problemOf(error, 'The token was not deleted');
			// Gone already is what was asked.
			if (problem.status !== 404) return problem;
		} finally {
			this.deleting = undefined;
		}
		this.tokens = this.tokens.filter((token) => token.id !== id);
		if (this.created?.id === id) this.created = undefined;
		return undefined;
	}
}
