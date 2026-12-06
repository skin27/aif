import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api/client.ts';
import type { CreatedToken, Token } from '../api/types.ts';
import { TokensStore, expired, validateToken } from './tokens.svelte.ts';

function tokenOf(id: string, changes: Partial<Token> = {}): Token {
	return {
		id,
		name: `token ${id}`,
		user: { id: 'ann', name: 'Ann' },
		roles: ['viewer'],
		createdAt: '2026-12-06T10:00:00Z',
		expiresAt: '2027-01-05T10:00:00Z',
		...changes
	};
}

function api(existing: Token[] = []) {
	return {
		listTokens: vi.fn(async () => ({ tokens: existing })),
		createToken: vi.fn(
			async (body: { name: string; roles: Token['roles']; expiresInDays: number }): Promise<CreatedToken> => ({
				...tokenOf('new', { name: body.name, roles: ['viewer', 'operator'] }),
				token: 'aif_pat_secret'
			})
		),
		deleteToken: vi.fn(async () => undefined)
	};
}

describe('a new token', () => {
	it('is checked as typed: a name, a role, 1 to 365 days', () => {
		expect(validateToken('deploy script', 'operator', '30')).toEqual({
			value: { name: 'deploy script', roles: ['operator'], expiresInDays: 30 },
			errors: {}
		});
		expect(validateToken('  ', 'viewer', '30').errors.name).toContain('required');
		expect(validateToken('x', 'viewer', '0').errors.days).toContain('1 to 365');
		expect(validateToken('x', 'viewer', '366').errors.days).toContain('1 to 365');
		expect(validateToken('x', 'viewer', '2.5').errors.days).toBeDefined();
		expect(validateToken('x', undefined, '30').value).toBeUndefined();
	});

	it('shows its value once: kept from the answer until let go, never in the list', async () => {
		const calls = api([tokenOf('old')]);
		const store = new TokensStore(calls);
		await store.load();

		expect(await store.create({ name: 'deploy script', roles: ['operator'], expiresInDays: 30 })).toBeUndefined();
		expect(calls.createToken).toHaveBeenCalledWith({ name: 'deploy script', roles: ['operator'], expiresInDays: 30 });
		expect(store.created?.token).toBe('aif_pat_secret');
		expect(store.tokens.map((token) => token.id)).toEqual(['new', 'old']);
		expect(store.tokens[0]).not.toHaveProperty('token');

		store.forget();
		expect(store.created).toBeUndefined();
		// Nothing reads it again: the list never had it.
		await store.load();
		expect(JSON.stringify(store.tokens)).not.toContain('aif_pat_secret');
	});

	it("is listed on an admin's list of their own id too", async () => {
		const store = new TokensStore(api());
		await store.load('ann');
		await store.create({ name: 'mine', roles: ['viewer'], expiresInDays: 1 });
		expect(store.tokens.map((token) => token.id)).toEqual(['new']);
	});

	it("goes when another user's list is shown, and does not come back with one's own", async () => {
		const store = new TokensStore(api());
		await store.load();
		await store.create({ name: 'x', roles: ['viewer'], expiresInDays: 1 });
		expect(store.created?.token).toBe('aif_pat_secret');
		await store.load('*');
		expect(store.created).toBeUndefined();
		await store.load();
		expect(store.created).toBeUndefined();
	});

	it('refused for a role one lacks: the problem names the field', async () => {
		const calls = api();
		calls.createToken.mockRejectedValueOnce(
			new ApiError({ title: 'Forbidden', status: 403, code: 'forbidden', field: 'roles', detail: 'you do not have the role admin' })
		);
		const store = new TokensStore(calls);
		const problem = await store.create({ name: 'x', roles: ['admin'], expiresInDays: 1 });
		expect(problem).toMatchObject({ status: 403, field: 'roles' });
		expect(store.created).toBeUndefined();
	});
});

describe('the tokens', () => {
	it("are one's own by default; an admin asks for another user's or everyone's", async () => {
		const calls = api();
		const store = new TokensStore(calls);
		await store.load();
		await store.load('*');
		await store.load('bob');
		expect(calls.listTokens.mock.calls).toEqual([[undefined], [{ user: '*' }], [{ user: 'bob' }]]);
		expect(store.user).toBe('bob');
	});

	it('a deleted one leaves the list, also when it was gone already', async () => {
		const calls = api([tokenOf('a'), tokenOf('b')]);
		calls.deleteToken.mockRejectedValueOnce(new ApiError({ title: 'Not Found', status: 404 }));
		const store = new TokensStore(calls);
		await store.load();
		expect(await store.revoke('a')).toBeUndefined();
		expect(store.tokens.map((token) => token.id)).toEqual(['b']);
	});

	it('tells an expired one', () => {
		expect(expired(tokenOf('x', { expiresAt: '2026-12-01T00:00:00Z' }), new Date('2026-12-06T00:00:00Z'))).toBe(true);
		expect(expired(tokenOf('x'), new Date('2026-12-06T00:00:00Z'))).toBe(false);
	});
});
