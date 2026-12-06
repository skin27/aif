// Slice 6 of the mock Factory: who a request is from, and what it may do.
//
// Two modes, as the contract says. `open` (the default): a request without
// credentials is the user `local` with every role; a request with a bearer
// token is that token's. `oidc`: a browser signs in through `/auth/login` and
// holds the cookie `aif_session`; a script sends a token. There is no real
// issuer: `/auth/login` signs in at once as the user a test chose with the
// hook below, or else shows a small page (the "issuer") where a person picks
// a user and a role.
//
// Every route names the least role it needs (see `roleOf`); a request without
// a valid session or token answers 401 `unauthenticated` (with
// `WWW-Authenticate`), one without the role 403 `forbidden` naming it.
//
// Hooks (see server.mjs for the rest):
//
//   POST /__mock/auth   {"mode":"oidc"|"open",
//                        "signInAs":{"id":"ann","name":"Ann","roles":["operator"],"email":"...",
//                                    "payloads":true} or null,
//                        "nextError":"denied"|"expired"|"failed",
//                        "endSessions":true}
//                       switches the mode; makes /auth/login sign in at once as that
//                       user (roles are completed; access to payloads only with
//                       "payloads": true, as the payload group of the issuer would give
//                       it); makes the next sign-in fail with
//                       that word; ends every session (their streams close, and the
//                       next request of their pages gets 401)
//   GET  /__mock/issuer?redirect=/path   the stand-in for the issuer's sign-in page

import { createHash, randomBytes } from 'node:crypto';

export const ROLES = ['viewer', 'operator', 'approver', 'admin'];
const LOCAL = Object.freeze({ id: 'local', name: 'local' });
const SESSION_HOURS = 12;
const MOST_TOKENS = 50;

/** Every role up to the highest of `roles`, in order: what the contract calls complete. */
export function complete(roles) {
	let highest = -1;
	for (const role of roles ?? []) highest = Math.max(highest, ROLES.indexOf(role));
	return ROLES.slice(0, highest + 1);
}

export function hasRole(identity, role) {
	return role === 'none' || (identity?.roles ?? []).includes(role);
}

/** A path of this app to come back to, as `/auth/login` takes it; `/` for anything else. */
function safePath(path) {
	if (typeof path !== 'string' || path.length > 2000) return '/';
	if (!path.startsWith('/') || path.startsWith('//') || path.includes('\\')) return '/';
	return path;
}

/**
 * The least role a route of /api needs, by the contract's `x-aif-role`.
 * `parts` is the path after /api. Rules of ownership are checked by the
 * routes themselves.
 */
export function roleOf(method, parts) {
	const [resource, , action] = parts;
	if (resource === 'health' || resource === 'session') return 'none';
	if (method === 'GET') return 'viewer';
	if (resource === 'tokens') return 'viewer';
	if (resource === 'changes' && action === 'approve') return 'approver';
	if (resource === 'sentinel' && parts.length === 1) return 'admin';
	return 'operator';
}

/**
 * @param {{ json: Function, problem: Function, iso: Function, closeStreams: (match: (identity: any) => boolean) => void }} env
 */
export function createAccess(env) {
	const { json, problem, iso, closeStreams } = env;

	let mode = 'open';
	/** Who `/auth/login` signs in as, without the issuer's page. */
	let signInAs;
	let nextError;
	/** @type {Map<string, { id: string, user: any, roles: string[], payloads: boolean, expiresAt: string }>} */
	const sessions = new Map();
	/** @type {Map<string, any>} by id; `hash` is the hash of the value */
	const tokens = new Map();
	/** The roles each user had at their last sign-in, which bound their tokens. */
	const signedRoles = new Map();
	let counter = 0;

	function reset() {
		mode = 'open';
		signInAs = undefined;
		nextError = undefined;
		sessions.clear();
		tokens.clear();
		signedRoles.clear();
	}

	const hashOf = (value) => createHash('sha256').update(value).digest('hex');

	function cookieOf(request) {
		for (const part of (request.headers.cookie ?? '').split(';')) {
			const [name, ...rest] = part.trim().split('=');
			if (name === 'aif_session') return rest.join('=');
		}
		return undefined;
	}

	/**
	 * Who a request is from: `{ user, roles, via, sessionId?, tokenId? }`; or
	 * `{ invalidToken: true }` for a bearer token that is unknown, expired or
	 * deleted; or undefined for no credentials in `oidc` mode.
	 */
	function identify(request) {
		const header = request.headers.authorization;
		if (typeof header === 'string' && header.length > 0) {
			// The header alone counts; the cookie is ignored.
			const value = /^Bearer\s+(.+)$/i.exec(header)?.[1]?.trim();
			const hash = value ? hashOf(value) : undefined;
			const token = [...tokens.values()].find((candidate) => candidate.hash === hash);
			if (!token || Date.parse(token.expiresAt) <= Date.now()) return { invalidToken: true };
			const minute = new Date(Math.floor(Date.now() / 60_000) * 60_000);
			token.lastUsedAt = iso(minute.getTime());
			// Bounded by the roles its user had at their last sign-in.
			const bound = signedRoles.get(token.user.id);
			const roles = bound ? token.roles.filter((role) => bound.includes(role)) : token.roles;
			// A token never has access to payloads.
			return { user: token.user, roles, payloads: false, via: 'token', tokenId: token.id };
		}
		if (mode === 'open') return { user: LOCAL, roles: [...ROLES], payloads: true, via: 'open' };
		const id = cookieOf(request);
		const session = id ? sessions.get(id) : undefined;
		if (!session) return undefined;
		if (Date.parse(session.expiresAt) <= Date.now()) {
			sessions.delete(id);
			return undefined;
		}
		return { user: session.user, roles: session.roles, payloads: session.payloads, via: 'session', sessionId: session.id };
	}

	function unauthenticated(response, withToken) {
		const body = JSON.stringify({
			title: 'Unauthenticated',
			status: 401,
			detail: withToken ? 'The token is unknown, expired or deleted.' : 'Sign in, or send a personal access token.',
			code: 'unauthenticated'
		});
		response.writeHead(401, {
			'Content-Type': 'application/problem+json',
			'Content-Length': Buffer.byteLength(body),
			'Cache-Control': 'no-store',
			'WWW-Authenticate': withToken ? 'Bearer realm="aif", error="invalid_token"' : 'Bearer realm="aif"'
		});
		response.end(body);
	}

	function forbidden(response, detail, field) {
		const extra = { code: 'forbidden' };
		if (field) extra.field = field;
		problem(response, 403, 'Forbidden', detail, extra);
	}

	/**
	 * Checks the credentials and the role a route needs. Answers the identity,
	 * or undefined after it answered 401 or 403 itself.
	 */
	function guard(request, response, role) {
		const identity = identify(request);
		if (identity?.invalidToken) {
			unauthenticated(response, true);
			return undefined;
		}
		if (role === 'none') return identity ?? { user: undefined, roles: [], payloads: false, via: 'none' };
		if (!identity) {
			unauthenticated(response, false);
			return undefined;
		}
		if (!hasRole(identity, role)) {
			forbidden(response, `needs the role ${role}`);
			return undefined;
		}
		return identity;
	}

	function sessionInfo(request) {
		const identity = identify(request);
		if (!identity || identity.invalidToken) return { mode, authenticated: false, roles: [], payloads: false };
		const info = { mode, authenticated: true, user: { ...identity.user }, roles: [...identity.roles], payloads: identity.payloads === true };
		if (identity.via === 'session') info.expiresAt = sessions.get(identity.sessionId)?.expiresAt;
		if (identity.via === 'token') info.expiresAt = tokens.get(identity.tokenId)?.expiresAt;
		if (info.expiresAt === undefined) delete info.expiresAt;
		return info;
	}

	function startSession(user, roles, payloads = false) {
		const id = randomBytes(18).toString('hex');
		const clean = { id: String(user.id), name: String(user.name ?? user.id) };
		if (typeof user.email === 'string') clean.email = user.email;
		const completed = complete(roles);
		sessions.set(id, { id, user: clean, roles: completed, payloads: payloads === true, expiresAt: iso(Date.now() + SESSION_HOURS * 3_600_000) });
		signedRoles.set(clean.id, completed);
		return id;
	}

	function redirect(response, location, cookie) {
		const headers = { Location: location, 'Cache-Control': 'no-store' };
		if (cookie) headers['Set-Cookie'] = cookie;
		response.writeHead(302, headers);
		response.end();
	}

	const sessionCookie = (id) => `aif_session=${id}; HttpOnly; SameSite=Lax; Path=/`;

	// --- /auth -------------------------------------------------------------------

	function authRoute(request, response, url) {
		const [, what] = url.pathname.split('/').filter(Boolean);
		const method = request.method ?? 'GET';
		if (what === 'logout' && method === 'POST') {
			const id = cookieOf(request);
			if (id && sessions.has(id) && !request.headers.authorization) {
				sessions.delete(id);
				closeStreams((identity) => identity?.sessionId === id);
			}
			response.writeHead(204, {
				'Cache-Control': 'no-store',
				'Set-Cookie': 'aif_session=; HttpOnly; SameSite=Lax; Path=/; Max-Age=0'
			});
			return response.end();
		}
		if (mode === 'open') return problem(response, 404, 'Not found', 'Nobody signs in in open mode.');
		if (what === 'login' && method === 'GET') {
			const back = safePath(url.searchParams.get('redirect') ?? '/');
			if (nextError) {
				const word = nextError;
				nextError = undefined;
				return redirect(response, `/?authError=${encodeURIComponent(word)}`);
			}
			if (signInAs) return redirect(response, back, sessionCookie(startSession(signInAs, signInAs.roles, signInAs.payloads)));
			return redirect(response, `/__mock/issuer?redirect=${encodeURIComponent(back)}`);
		}
		if (what === 'callback' && method === 'GET') {
			if (url.searchParams.get('error')) return redirect(response, '/?authError=denied');
			try {
				const user = JSON.parse(Buffer.from(url.searchParams.get('code') ?? '', 'base64url').toString('utf8'));
				if (typeof user?.id !== 'string' || user.id === '') throw new Error('no user');
				const roles = ROLES.includes(user.role) ? [user.role] : [];
				const id = startSession({ id: user.id, name: user.name || user.id }, roles, user.payloads === true);
				return redirect(response, safePath(url.searchParams.get('state') ?? '/'), sessionCookie(id));
			} catch {
				return redirect(response, '/?authError=failed');
			}
		}
		return problem(response, 404, 'Not found', `No route for ${method} ${url.pathname}.`);
	}

	/** The issuer's sign-in page, as plain HTML: a user, a role, Sign in or Cancel. */
	function issuerPage(response, url) {
		const back = safePath(url.searchParams.get('redirect') ?? '/');
		const escape = (text) => text.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
		const html = `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Mock issuer</title>
<style>body{font:15px system-ui;max-width:26rem;margin:12vh auto;padding:0 16px}label{display:block;margin:10px 0 4px}input,select{width:100%;padding:6px}button{margin-top:14px;padding:6px 14px}</style></head>
<body><h1>Mock identity provider</h1><p>Sign in to the AIF Factory as:</p>
<form method="get" action="/__mock/issuer/submit">
<input type="hidden" name="redirect" value="${escape(back)}">
<label for="id">User id</label><input id="id" name="id" value="ann" required>
<label for="name">Name</label><input id="name" name="name" value="Ann Example">
<label for="role">Role</label><select id="role" name="role">${['none', ...ROLES].map((role) => `<option value="${role}"${role === 'operator' ? ' selected' : ''}>${role}</option>`).join('')}</select>
<label><input type="checkbox" name="payloads" value="yes" style="width:auto"> In the payload group (access to payloads)</label>
<button type="submit" name="action" value="signin">Sign in</button> <button type="submit" name="action" value="cancel">Cancel</button>
</form></body></html>`;
		response.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8', 'Content-Length': Buffer.byteLength(html), 'Cache-Control': 'no-store' });
		response.end(html);
	}

	function issuerSubmit(response, url) {
		const back = safePath(url.searchParams.get('redirect') ?? '/');
		if (url.searchParams.get('action') === 'cancel') return redirect(response, `/auth/callback?error=access_denied&state=${encodeURIComponent(back)}`);
		const code = Buffer.from(
			JSON.stringify({ id: url.searchParams.get('id') ?? '', name: url.searchParams.get('name') ?? '', role: url.searchParams.get('role'), payloads: url.searchParams.get('payloads') === 'yes' })
		).toString('base64url');
		return redirect(response, `/auth/callback?code=${code}&state=${encodeURIComponent(back)}`);
	}

	// --- /api/tokens --------------------------------------------------------------

	function tokenOut(token) {
		const out = { id: token.id, name: token.name, user: { ...token.user }, roles: [...token.roles], createdAt: token.createdAt, expiresAt: token.expiresAt };
		if (token.lastUsedAt) out.lastUsedAt = token.lastUsedAt;
		return out;
	}

	/** Whose a `user` filter asks for: a user id, `*`, or the caller's own; or a refusal. */
	function whose(identity, user) {
		if (user === null || user === undefined || user === identity.user.id) return { id: identity.user.id };
		if (!hasRole(identity, 'admin')) return { refused: user === '*' ? "needs the role admin to read everyone's" : "needs the role admin to read another user's" };
		return user === '*' ? { all: true } : { id: user };
	}

	async function tokenRoute(request, response, url, parts, method, identity, readJson) {
		const [, id] = parts;
		if (parts.length === 1 && method === 'GET') {
			const asked = whose(identity, url.searchParams.get('user'));
			if (asked.refused) return forbidden(response, asked.refused);
			const forgetBefore = Date.now() - 30 * 24 * 3_600_000;
			const list = [...tokens.values()]
				.filter((token) => Date.parse(token.expiresAt) > forgetBefore)
				.filter((token) => asked.all || token.user.id === asked.id)
				.sort((a, b) => (a.createdAt < b.createdAt ? 1 : a.createdAt > b.createdAt ? -1 : a.seq < b.seq ? 1 : -1))
				.map(tokenOut);
			return json(response, 200, { tokens: list });
		}
		if (parts.length === 1 && method === 'POST') {
			if (identity.via === 'token') return forbidden(response, 'a new token needs a session, not a token');
			let body;
			try {
				body = await readJson(request);
			} catch (error) {
				return problem(response, 400, 'Invalid request', error.message);
			}
			if (typeof body.name !== 'string' || body.name.length < 1 || body.name.length > 100) {
				return problem(response, 400, 'Invalid name', 'name is 1 to 100 characters.', { field: 'name' });
			}
			if (!Array.isArray(body.roles) || body.roles.length < 1 || body.roles.some((role) => !ROLES.includes(role))) {
				return problem(response, 400, 'Invalid roles', `roles is a list of ${ROLES.join(', ')}.`, { field: 'roles' });
			}
			const days = body.expiresInDays;
			if (!Number.isInteger(days) || days < 1 || days > 365) {
				return problem(response, 400, 'Invalid expiry', 'expiresInDays is a whole number from 1 to 365.', { field: 'expiresInDays' });
			}
			const missing = body.roles.find((role) => !identity.roles.includes(role));
			if (missing) return forbidden(response, `a token can have only roles you have; you do not have the role ${missing}`, 'roles');
			const own = [...tokens.values()].filter((token) => token.user.id === identity.user.id);
			if (own.length >= MOST_TOKENS) return problem(response, 409, 'Too many tokens', `A user has at most ${MOST_TOKENS} tokens.`);
			const value = `aif_pat_${randomBytes(24).toString('base64url')}`;
			counter += 1;
			const token = {
				id: `t${counter.toString(36)}${randomBytes(3).toString('hex')}`,
				seq: counter,
				name: body.name,
				user: { id: identity.user.id, name: identity.user.name },
				roles: complete(body.roles),
				createdAt: iso(),
				expiresAt: iso(Date.now() + days * 24 * 3_600_000),
				hash: hashOf(value)
			};
			tokens.set(token.id, token);
			return json(response, 201, { ...tokenOut(token), token: value });
		}
		if (parts.length === 2 && method === 'DELETE') {
			const token = tokens.get(id);
			const mine = token && token.user.id === identity.user.id;
			if (!token || (!mine && !hasRole(identity, 'admin'))) return problem(response, 404, 'Token not found', `There is no token "${id}".`);
			tokens.delete(id);
			closeStreams((streamIdentity) => streamIdentity?.tokenId === id);
			response.writeHead(204, { 'Cache-Control': 'no-store' });
			return response.end();
		}
		return problem(response, 405, 'Method not allowed');
	}

	// --- hooks ----------------------------------------------------------------------

	function hook(response, parts, method, body) {
		if (parts[0] !== 'auth' || method !== 'POST') return undefined;
		if (body.mode === 'oidc' || body.mode === 'open') mode = body.mode;
		if (body.signInAs === null) signInAs = undefined;
		else if (body.signInAs && typeof body.signInAs.id === 'string') {
			signInAs = {
				id: body.signInAs.id,
				name: typeof body.signInAs.name === 'string' ? body.signInAs.name : body.signInAs.id,
				roles: Array.isArray(body.signInAs.roles) ? body.signInAs.roles.filter((role) => ROLES.includes(role)) : []
			};
			if (typeof body.signInAs.email === 'string') signInAs.email = body.signInAs.email;
			if (body.signInAs.payloads === true) signInAs.payloads = true;
		}
		if (typeof body.nextError === 'string') nextError = body.nextError;
		if (body.endSessions === true) {
			const ended = new Set(sessions.keys());
			sessions.clear();
			closeStreams((identity) => identity?.sessionId !== undefined && ended.has(identity.sessionId));
		}
		return json(response, 200, { mode, signInAs: signInAs ?? null, sessions: sessions.size });
	}

	return {
		reset,
		identify,
		guard,
		forbidden,
		unauthenticated,
		sessionInfo,
		authRoute,
		issuerPage,
		issuerSubmit,
		tokenRoute,
		whose,
		hook,
		get mode() {
			return mode;
		}
	};
}
