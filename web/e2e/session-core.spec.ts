// Who the page is, written to hold against the mock and against the real
// Factory (AIF_BASE_URL), in either mode: what GET /api/session says is what
// the page shows. In `open` mode the page is the user `local` with every
// role and shows the fleet; in `oidc` mode, without a session, it shows the
// sign-in, which leads to /auth/login and back to the path it is on. It
// uses no hook of the mock and changes nothing.

import { expect, test } from '@playwright/test';

type SessionInfo = {
	mode: 'open' | 'oidc';
	authenticated: boolean;
	user?: { id: string; name: string };
	roles: string[];
};

test('the page shows the session GET /api/session reports, in either mode', async ({ page, request }) => {
	const answer = await request.get('/api/session');
	expect(answer.status()).toBe(200);
	expect(answer.headers()['cache-control']).toBe('no-store');
	const session = (await answer.json()) as SessionInfo;
	expect(['open', 'oidc']).toContain(session.mode);
	expect(Array.isArray(session.roles)).toBe(true);

	await page.goto('/i/orders?tab=notes');

	if (session.authenticated) {
		// Open mode (or a session this context holds): the app, with who it is.
		expect(session.user).toBeDefined();
		await expect(page.getByTestId('user-name').first()).toHaveText(session.user?.name ?? '');
		if (session.mode === 'open') expect(session.roles).toEqual(['viewer', 'operator', 'approver', 'admin']);
	} else {
		// A browser without a session in oidc mode: the sign-in, coming back here.
		expect(session.mode).toBe('oidc');
		expect(session.roles).toEqual([]);
		const signIn = page.getByTestId('sign-in');
		await expect(signIn).toBeVisible();
		await expect(signIn).toHaveAttribute('href', '/auth/login?redirect=%2Fi%2Forders%3Ftab%3Dnotes');
		// The API agrees: nothing but the session without credentials.
		const refused = await request.get('/api/integrations');
		expect(refused.status()).toBe(401);
		expect(((await refused.json()) as { code?: string }).code).toBe('unauthenticated');
	}
});
