<script lang="ts">
	import { page } from '$app/state';
	import { authErrorText, loginHref, returnPath } from '#lib/stores/session.svelte.ts';
	import { getSession } from '#lib/stores/context.ts';

	// The page of a browser without a session, in `oidc` mode: a link to the
	// sign-in, which comes back to the path the page is on. Why the sign-in
	// did not work (`?authError=`) and that a session ended are said plainly.
	// A user who signed in but has no role is told so, and can sign out.
	const session = getSession();

	const authError = $derived(page.url.searchParams.get('authError'));
	const href = $derived(loginHref(returnPath(page.url)));
	const user = $derived(session.info?.user);
</script>

<svelte:head>
	<title>Sign in · AIF Factory</title>
</svelte:head>

<main class="signin" data-testid="signin">
	<h1 class="brand">
		<svg viewBox="0 0 32 32" width="26" height="26" aria-hidden="true">
			<path d="M4 23 11 11l5 7 4-10 8 15" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" />
		</svg>
		<span>AIF <span class="sub">Factory</span></span>
	</h1>

	{#if session.roleless}
		<section class="box" aria-labelledby="signin-title" data-testid="no-role">
			<h2 id="signin-title">You have no role here</h2>
			<p>
				You are signed in as <strong data-testid="signin-user">{user?.name ?? 'someone'}</strong>, but none of your groups
				gives a role in this Factory. Ask an admin for one, then sign in again.
			</p>
			<p>
				<button type="button" class="btn" onclick={() => session.signOut()} disabled={session.signingOut} data-testid="sign-out">
					{session.signingOut ? 'Signing out…' : 'Sign out'}
				</button>
			</p>
			{#if session.signOutError}
				<p class="problem" role="alert" data-testid="sign-out-error">{session.signOutError}</p>
			{/if}
		</section>
	{:else if session.mode === 'oidc'}
		<section class="box" aria-labelledby="signin-title">
			<h2 id="signin-title">Sign in</h2>
			{#if authError}
				<p class="problem" role="alert" data-testid="auth-error" data-error={authError === 'denied' || authError === 'expired' ? authError : 'failed'}>{authErrorText(authError)}</p>
			{:else if session.ended}
				<p class="notice" role="status" data-testid="session-ended">Your session ended. Sign in again to go on where you were.</p>
			{/if}
			<p>The Factory signs you in with your organisation's identity provider. Your roles come from your groups there.</p>
			<p><a class="btn primary" {href} data-testid="sign-in">Sign in</a></p>
		</section>
	{:else}
		<section class="box" aria-labelledby="signin-title">
			<h2 id="signin-title">Not signed in</h2>
			<p>The Factory does not take this page's credentials. Load the page again.</p>
			<p><a class="btn" href={page.url.pathname}>Load again</a></p>
		</section>
	{/if}
</main>

<style>
	.signin {
		display: flex;
		flex-direction: column;
		align-items: center;
		gap: 18px;
		max-width: 30rem;
		margin: 14vh auto 0;
		padding: 0 16px;
	}

	.brand {
		display: flex;
		align-items: center;
		gap: 10px;
		font-size: 1.3rem;
		font-weight: 700;
	}

	.brand svg {
		color: var(--series);
	}

	.sub {
		font-weight: 500;
		color: var(--ink-2);
	}

	.box {
		display: flex;
		flex-direction: column;
		gap: 12px;
		width: 100%;
		padding: 20px 22px;
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: var(--radius);
	}

	h2 {
		font-size: 1.1rem;
	}

	.box p {
		color: var(--ink-2);
	}

	.box strong {
		color: var(--ink);
	}

	.problem,
	.notice {
		padding: 6px 10px;
		color: var(--ink) !important;
		overflow-wrap: anywhere;
	}

	.problem {
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.notice {
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}
</style>
