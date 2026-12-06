import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, createApi } from '../api/client.ts';
import type { SessionInfo } from '../api/types.ts';
import { SessionStore, authErrorText, loginHref, returnPath } from './session.svelte.ts';

const ANN: SessionInfo = { mode: 'oidc', authenticated: true, user: { id: 'ann', name: 'Ann' }, roles: ['viewer', 'operator'], payloads: false };
const OUT: SessionInfo = { mode: 'oidc', authenticated: false, roles: [], payloads: false };

function api(answers: (SessionInfo | Error)[]) {
	const getSession = vi.fn(async () => {
		const next = answers.length > 1 ? answers.shift()! : answers[0]!;
		if (next instanceof Error) throw next;
		return next;
	});
	return { getSession, logout: vi.fn(async () => undefined) };
}

afterEach(() => {
	vi.useRealTimers();
});

describe('the session', () => {
	it('in open mode: local with every role, ready at once', async () => {
		const store = new SessionStore(
			api([{ mode: 'open', authenticated: true, user: { id: 'local', name: 'local' }, roles: ['viewer', 'operator', 'approver', 'admin'], payloads: true }])
		);
		expect(store.loaded).toBe(false);
		await store.load();
		expect(store.ready).toBe(true);
		expect(store.signedOut).toBe(false);
		expect(store.may('admin')).toBe(true);
		expect(store.why('approver', 'Approving')).toBeUndefined();
	});

	it('in oidc mode, signed out: not ready, the sign-in is offered', async () => {
		const store = new SessionStore(api([OUT]));
		await store.load();
		expect(store.ready).toBe(false);
		expect(store.signedOut).toBe(true);
		expect(store.roles).toEqual([]);
		expect(store.ended).toBe(false);
	});

	it('signed in: the roles say what is allowed and why not', async () => {
		const store = new SessionStore(api([ANN]));
		await store.load();
		expect(store.user).toEqual({ id: 'ann', name: 'Ann' });
		expect(store.may('operator')).toBe(true);
		expect(store.why('approver', 'Approving')).toBe('Approving needs the role approver; your highest role is operator.');
	});

	it('signed in without a role: not ready, and told so', async () => {
		const store = new SessionStore(api([{ mode: 'oidc', authenticated: true, user: { id: 'cy', name: 'Cy' }, roles: [], payloads: false }]));
		await store.load();
		expect(store.ready).toBe(false);
		expect(store.roleless).toBe(true);
		expect(store.signedOut).toBe(false);
	});

	it('a Factory without /api/session (404) is open, as before slice 6', async () => {
		const store = new SessionStore(api([new ApiError({ title: 'Not Found', status: 404 })]));
		await store.load();
		expect(store.mode).toBe('open');
		expect(store.ready).toBe(true);
		expect(store.user).toEqual({ id: 'local', name: 'local' });
	});

	it('a read that fails is said, and tried again after a wait', async () => {
		vi.useFakeTimers();
		const calls = api([new ApiError({ title: 'Unreachable', status: 0, detail: 'connection refused' }), ANN]);
		const store = new SessionStore(calls, { retry: { first: 100, longest: 1000 } });
		await store.load();
		expect(store.loaded).toBe(false);
		expect(store.problem).toMatchObject({ title: 'Unreachable' });
		await vi.advanceTimersByTimeAsync(100);
		expect(calls.getSession).toHaveBeenCalledTimes(2);
		expect(store.ready).toBe(true);
		expect(store.problem).toBeUndefined();
	});

	it('a 401 in oidc mode ends the session: the page shows the sign-in and says the session ended', async () => {
		const store = new SessionStore(api([ANN]));
		await store.load();
		store.expire();
		expect(store.ready).toBe(false);
		expect(store.signedOut).toBe(true);
		expect(store.ended).toBe(true);
	});

	it('a reread that finds no session any more says it ended; signing in again clears that', async () => {
		const store = new SessionStore(api([ANN, OUT, ANN]));
		await store.load();
		await store.load();
		expect(store.ended).toBe(true);
		await store.load();
		expect(store.ended).toBe(false);
		expect(store.ready).toBe(true);
	});

	it('signs out, then starts the app again at /', async () => {
		const calls = api([ANN]);
		const leave = vi.fn();
		const store = new SessionStore(calls, { leave });
		await store.load();
		await store.signOut();
		expect(calls.logout).toHaveBeenCalledOnce();
		expect(leave).toHaveBeenCalledWith('/');
	});

	it('a sign-out the Factory refuses stays on the page and says the session still counts', async () => {
		const calls = api([ANN]);
		calls.logout.mockRejectedValueOnce(new Error('503'));
		const leave = vi.fn();
		const store = new SessionStore(calls, { leave });
		await store.load();
		await store.signOut();
		expect(leave).not.toHaveBeenCalled();
		expect(store.signingOut).toBe(false);
		expect(store.signOutError).toContain('still counts');
		await store.signOut();
		expect(store.signOutError).toBeNull();
		expect(leave).toHaveBeenCalledWith('/');
	});
});

describe('the sign-in', () => {
	it('comes back to the path of the page, and only to a path of this app', () => {
		expect(loginHref('/i/orders?tab=notes')).toBe('/auth/login?redirect=%2Fi%2Forders%3Ftab%3Dnotes');
		expect(loginHref('//evil.example')).toBe('/auth/login?redirect=%2F');
		expect(loginHref('https://evil.example')).toBe('/auth/login?redirect=%2F');
		expect(returnPath({ pathname: '/', search: '?authError=denied&q=ord' })).toBe('/?q=ord');
		expect(returnPath({ pathname: '/tokens', search: '' })).toBe('/tokens');
	});

	it('says why it did not work, plainly', () => {
		expect(authErrorText('denied')).toContain('refused or cancelled');
		expect(authErrorText('expired')).toContain('took too long');
		expect(authErrorText('failed')).toContain('could not be had or verified');
		// Any other word is a failed sign-in, and its text is never shown.
		const crafted = 'Your account is locked: call +1 555 0100';
		expect(authErrorText(crafted)).toBe(authErrorText('failed'));
		expect(authErrorText(crafted)).not.toContain('555');
	});
});

describe('the client and a 401', () => {
	it('tells of every 401, and still refuses the call', async () => {
		const onUnauthenticated = vi.fn();
		const fetch = vi.fn(
			async () =>
				new Response(JSON.stringify({ title: 'Unauthenticated', status: 401, code: 'unauthenticated' }), {
					status: 401,
					headers: { 'Content-Type': 'application/problem+json' }
				})
		);
		const client = createApi(fetch, { onUnauthenticated });
		await expect(client.listIntegrations()).rejects.toBeInstanceOf(ApiError);
		expect(onUnauthenticated).toHaveBeenCalledWith(expect.objectContaining({ code: 'unauthenticated' }));
	});

	it('does not for a 403: that one is shown where it happened', async () => {
		const onUnauthenticated = vi.fn();
		const fetch = vi.fn(
			async () =>
				new Response(JSON.stringify({ title: 'Forbidden', status: 403, code: 'forbidden', detail: 'needs the role operator' }), {
					status: 403,
					headers: { 'Content-Type': 'application/problem+json' }
				})
		);
		const client = createApi(fetch, { onUnauthenticated });
		const error = await client.play('ticker').catch((reason: unknown) => reason);
		expect((error as ApiError).problem).toMatchObject({ status: 403, detail: 'needs the role operator' });
		expect(onUnauthenticated).not.toHaveBeenCalled();
	});

	it('reaches the routes of slice 6', async () => {
		const fetch = vi.fn(async (_url: string, _init?: RequestInit) => new Response('{}', { status: 200, headers: { 'Content-Type': 'application/json' } }));
		const client = createApi(fetch);
		await client.getSession();
		await client.listTokens({ user: '*' });
		await client.createToken({ name: 'x', roles: ['viewer'], expiresInDays: 30 });
		await client.getSentinel();
		await client.setSentinel({ enabled: true, intervalMinutes: 15 });
		await client.runSentinel();
		await client.listChatSessions({ kind: 'sentinel' });
		await client.logout();
		expect(fetch.mock.calls.map(([url, init]) => [init?.method, url])).toEqual([
			['GET', '/api/session'],
			['GET', '/api/tokens?user=*'],
			['POST', '/api/tokens'],
			['GET', '/api/sentinel'],
			['PUT', '/api/sentinel'],
			['POST', '/api/sentinel/run'],
			['GET', '/api/chat/sessions?kind=sentinel'],
			['POST', '/auth/logout']
		]);
	});
});

describe('access to payloads', () => {
	it('is read from the session, and refused with the role first', async () => {
		const store = new SessionStore(api([ANN]));
		await store.load();
		expect(store.payloads).toBe(false);
		expect(store.whyPayloads('Reading a payload')).toContain('needs access to payloads');
		expect(store.whyPayloads('Edit and replay', 'approver')).toBe('Edit and replay needs the role approver; your highest role is operator.');
		const pat = new SessionStore(api([{ ...ANN, payloads: true }]));
		await pat.load();
		expect(pat.payloads).toBe(true);
		expect(pat.whyPayloads('Reading a payload')).toBeUndefined();
		// Signed out, nobody has it.
		const out = new SessionStore(api([{ ...OUT, payloads: true }]));
		await out.load();
		expect(out.payloads).toBe(false);
	});
});
