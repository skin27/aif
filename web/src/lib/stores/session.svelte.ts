// SessionStore owns who this page is: the Factory's mode, whether the page
// is signed in, its user and its roles (`GET /api/session`). It is read once
// when the app starts, before anything else is asked of the Factory, and
// again when something says the session may have ended: a 401 from any call,
// or a fleet stream that the browser gave up on (its reconnect got 401).
//
// In `open` mode nothing changes for the user: they are `local` with every
// role. In `oidc` mode a page without a session shows the sign-in page,
// which links to `/auth/login` with the path to come back to. A Factory of
// slice 5 or older has no `/api/session` (404): it is taken as `open`, as it
// was then.

import { ApiError, type Api } from '../api/client.ts';
import type { Problem, Role, SessionInfo } from '../api/types.ts';
import { backoff } from '../problem.ts';
import { ROLES, hasRole, payloadRefusal, refusal } from '../roles.ts';

type SessionApi = Pick<Api, 'getSession' | 'logout'>;

export interface SessionStoreOptions {
	/** Leaves the page for `href`, reloading the app; the browser's by default. */
	leave?: (href: string) => void;
	/** The first and the longest wait before a failed read is tried again, in milliseconds. */
	retry?: { first: number; longest: number };
}

/** What a Factory without `/api/session` is: open, as before slice 6. */
const OPEN: SessionInfo = { mode: 'open', authenticated: true, user: { id: 'local', name: 'local' }, roles: [...ROLES], payloads: true };

function problemOf(error: unknown): Problem {
	return error instanceof ApiError ? error.problem : { title: 'The session cannot be read', status: 0, detail: String(error) };
}

/** The href of the sign-in that comes back to `path` (a path of this app, with its query). */
export function loginHref(path: string): string {
	// The Factory takes one leading slash, no scheme, no host; anything else becomes `/`.
	const safe = path.startsWith('/') && !path.startsWith('//') && !path.includes('\\') ? path : '/';
	return `/auth/login?redirect=${encodeURIComponent(safe)}`;
}

/** A path without the `authError` the Factory put on it: where to come back to after signing in. */
export function returnPath(location: Pick<Location, 'pathname' | 'search'>): string {
	const query = new URLSearchParams(location.search);
	query.delete('authError');
	const search = query.toString();
	return location.pathname + (search ? `?${search}` : '');
}

/**
 * What `?authError=` says, in words. Only the contract's words have a
 * message; anything else is a failed sign-in, and its text is never shown:
 * a crafted link must not put its words on this page.
 */
export function authErrorText(word: string): string {
	switch (word) {
		case 'denied':
			return 'The sign-in was refused or cancelled at the identity provider.';
		case 'expired':
			return 'The sign-in took too long or did not match. Sign in again.';
		default:
			return "The sign-in did not work: the identity provider's answer could not be had or verified. Try again, or ask an admin.";
	}
}

export class SessionStore {
	/** The session, as the Factory said last; `undefined` before it said. */
	info = $state.raw<SessionInfo>();
	/** Why the session could not be read; it is tried again by itself. */
	problem = $state.raw<Problem>();
	/** The page was signed in and is not any more: its session ended (a 401). */
	ended = $state(false);
	/** A sign-out is on its way. */
	signingOut = $state(false);
	/** Why the last sign-out did not work, if it did not. */
	signOutError = $state<string | null>(null);

	readonly #api: SessionApi;
	readonly #leave: (href: string) => void;
	readonly #retry: { first: number; longest: number };
	#attempts = 0;
	#timer?: ReturnType<typeof setTimeout>;
	#reading?: Promise<void>;

	constructor(api: SessionApi, options: SessionStoreOptions = {}) {
		this.#api = api;
		this.#leave = options.leave ?? ((href) => window.location.assign(href));
		this.#retry = options.retry ?? { first: 1000, longest: 15_000 };
	}

	get loaded(): boolean {
		return this.info !== undefined;
	}

	get mode(): SessionInfo['mode'] | undefined {
		return this.info?.mode;
	}

	get user() {
		return this.info?.authenticated ? this.info.user : undefined;
	}

	get roles(): readonly Role[] {
		return this.info?.authenticated ? this.info.roles : [];
	}

	/** Whether the page may use the app: signed in (or open), with a role. */
	get ready(): boolean {
		return this.info?.authenticated === true && this.info.roles.length > 0;
	}

	/** Whether the page must sign in first. */
	get signedOut(): boolean {
		return this.info !== undefined && !this.info.authenticated;
	}

	/** Signed in, but with no role: nothing to see but this. */
	get roleless(): boolean {
		return this.info?.authenticated === true && this.info.roles.length === 0;
	}

	/** Whether the session has `role`. */
	may(role: Role): boolean {
		return hasRole(this.roles, role);
	}

	/** Why `what` is not allowed, as a sentence; `undefined` when it is. */
	why(role: Role, what: string): string | undefined {
		return refusal(this.roles, role, what);
	}

	/** Whether the page has access to payloads (`SessionInfo.payloads`). */
	get payloads(): boolean {
		return this.info?.authenticated === true && this.info.payloads === true;
	}

	/**
	 * Why `what`, which reads or changes a payload, is not allowed: the role
	 * it needs first, then access to payloads. `undefined` when it is.
	 */
	whyPayloads(what: string, role: Role = 'viewer'): string | undefined {
		return refusal(this.roles, role, what) ?? payloadRefusal(this.payloads, what);
	}

	/** Reads the session; a failure is tried again after a growing wait. */
	load(): Promise<void> {
		this.#reading ??= this.#read().finally(() => (this.#reading = undefined));
		return this.#reading;
	}

	async #read(): Promise<void> {
		clearTimeout(this.#timer);
		const before = this.info;
		try {
			const info = await this.#api.getSession();
			this.#take(info, before);
		} catch (error) {
			const problem = problemOf(error);
			if (problem.status === 404) {
				// A Factory from before slice 6: open, as it was then.
				this.#take(OPEN, before);
				return;
			}
			this.problem = problem;
			this.#attempts += 1;
			this.#timer = setTimeout(() => void this.load(), backoff(this.#attempts, this.#retry.first, this.#retry.longest));
		}
	}

	#take(info: SessionInfo, before: SessionInfo | undefined): void {
		this.#attempts = 0;
		this.problem = undefined;
		if (before?.authenticated && !info.authenticated) this.ended = true;
		if (info.authenticated) this.ended = false;
		this.info = info;
	}

	/**
	 * A call answered 401: the session ended, or the Factory no longer knows
	 * it. The page shows the sign-in, at the path it is on.
	 */
	expire(): void {
		if (this.info?.mode === 'oidc') {
			if (this.info.authenticated) this.ended = true;
			this.info = { mode: 'oidc', authenticated: false, roles: [], payloads: false };
			return;
		}
		// In open mode a browser sends no token: what changed is asked.
		void this.load();
	}

	/** Signs out, then starts the app again: it shows the sign-in. */
	async signOut(): Promise<void> {
		if (this.signingOut) return;
		this.signingOut = true;
		this.signOutError = null;
		try {
			await this.#api.logout();
		} catch {
			// A Factory that could not forget the session (503) or could not be
			// reached: the session still counts, so the page stays and says so.
			this.signOutError = 'Signing out did not work: the session still counts. Try again.';
			this.signingOut = false;
			return;
		}
		this.#leave('/');
	}

	close(): void {
		clearTimeout(this.#timer);
	}
}
