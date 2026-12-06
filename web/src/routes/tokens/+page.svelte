<script lang="ts">
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { tick, untrack } from 'svelte';
	import type { Problem, Role, Token } from '#lib/api/types.ts';
	import Confirm from '#lib/components/design/Confirm.svelte';
	import UserMenu from '#lib/components/UserMenu.svelte';
	import { formatWhen } from '#lib/format.ts';
	import { describeProblem } from '#lib/problem.ts';
	import { ROLES, highestRole, rolesUpTo } from '#lib/roles.ts';
	import { getApi, getSession } from '#lib/stores/context.ts';
	import { MOST_DAYS, TokensStore, expired, validateToken } from '#lib/stores/tokens.svelte.ts';

	// Personal access tokens: for scripts and for the Factory's MCP endpoint.
	// One's own are listed and made here; a new token's value is shown once,
	// with a copy button, and never again. An admin can look at another
	// user's tokens, or everyone's (`?user=`), and delete them.
	const session = getSession();
	const tokens = new TokensStore(getApi());
	const uid = $props.id();

	const isAdmin = $derived(session.may('admin'));
	/** Whose tokens the URL asks for: an admin's choice; anyone else sees their own. */
	const whose = $derived(isAdmin ? (page.url.searchParams.get('user') ?? undefined) : undefined);
	const own = $derived(whose === undefined || whose === session.user?.id);
	const myRoles = $derived(ROLES.filter((role) => session.may(role)));

	$effect(() => {
		const user = whose;
		untrack(() => void tokens.load(user));
	});

	// --- making one ---------------------------------------------------------

	let name = $state('');
	let role = $state<Role>();
	let daysText = $state('30');
	let tried = $state(false);
	let refused = $state.raw<{ name?: string; role?: string; form?: string }>({});
	let nameInput: HTMLInputElement | undefined = $state();
	let daysInput: HTMLInputElement | undefined = $state();
	let createdHeading: HTMLElement | undefined = $state();
	let valueInput: HTMLInputElement | undefined = $state();
	let copied = $state<'copied' | 'failed'>();

	const chosenRole = $derived(role ?? myRoles[0]);
	const checked = $derived(validateToken(name, chosenRole, daysText));
	const nameError = $derived((tried ? checked.errors.name : undefined) ?? refused.name);
	const daysError = $derived(tried ? checked.errors.days : undefined);

	async function create(event: SubmitEvent) {
		event.preventDefault();
		tried = true;
		refused = {};
		copied = undefined;
		const value = checked.value;
		if (!value) {
			await tick();
			(checked.errors.name ? nameInput : daysInput)?.focus();
			return;
		}
		const problem = await tokens.create(value);
		if (problem) {
			refused = refusalOf(problem);
			return;
		}
		tried = false;
		name = '';
		await tick();
		createdHeading?.focus();
	}

	function refusalOf(problem: Problem) {
		const text = describeProblem(problem);
		if (problem.field === 'roles') return { role: text };
		if (problem.field === 'name') return { name: text };
		return { form: text };
	}

	async function copy() {
		const value = tokens.created?.token;
		if (!value) return;
		try {
			await navigator.clipboard.writeText(value);
			copied = 'copied';
		} catch {
			// No clipboard (an insecure origin, a refusal): the text is selected for the user to copy.
			valueInput?.select();
			copied = 'failed';
		}
	}

	async function done() {
		tokens.forget();
		copied = undefined;
		await tick();
		nameInput?.focus();
	}

	// --- deleting one -------------------------------------------------------

	let asked = $state.raw<Token>();
	let confirming = $state(false);
	let revokeProblem = $state.raw<Problem>();
	let listHeading: HTMLElement | undefined = $state();

	async function revoke() {
		const token = asked;
		if (!token) return;
		revokeProblem = await tokens.revoke(token.id);
		await tick();
		listHeading?.focus();
	}

	// --- whose (an admin) ---------------------------------------------------

	let choice = $state<'mine' | 'everyone' | 'user'>('mine');
	let userId = $state('');

	// The choice follows the URL: Back, Forward and links included.
	$effect(() => {
		const user = whose;
		choice = user === '*' ? 'everyone' : user ? 'user' : 'mine';
		userId = user && user !== '*' ? user : '';
	});

	function showWhose(event: SubmitEvent) {
		event.preventDefault();
		const user = choice === 'everyone' ? '*' : choice === 'user' && userId.trim() ? userId.trim() : undefined;
		void goto(user ? `/tokens?user=${encodeURIComponent(user)}` : '/tokens');
	}

	const when = (iso: string | undefined) => (iso ? formatWhen(new Date(iso)) : undefined);
</script>

<svelte:head>
	<title>Personal access tokens · AIF Factory</title>
</svelte:head>

<div class="shell">
	<header class="top">
		<a class="brand" href="/">
			<svg viewBox="0 0 32 32" width="20" height="20" aria-hidden="true">
				<path d="M4 23 11 11l5 7 4-10 8 15" fill="none" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round" />
			</svg>
			<span>AIF <span class="sub">Factory</span></span>
		</a>
		<span class="spacer"></span>
		<UserMenu />
	</header>

	<main class="page" data-testid="tokens-page">
		<h1>Personal access tokens</h1>
		<p class="note">
			A token acts as you, with the roles you give it, for scripts and for agents that use the Factory's MCP endpoint. Send it
			as <code>Authorization: Bearer &lt;token&gt;</code>. It cannot approve or reject change requests, and it cannot make
			tokens.
		</p>

		{#if isAdmin}
			<form class="whose" onsubmit={showWhose} aria-labelledby="{uid}-whose" data-testid="tokens-whose">
				<h2 id="{uid}-whose" class="sr-only">Whose tokens</h2>
				<label>
					Whose tokens
					<select class="input" bind:value={choice} data-testid="tokens-whose-choice">
						<option value="mine">Mine</option>
						<option value="everyone">Everyone's</option>
						<option value="user">A user's</option>
					</select>
				</label>
				{#if choice === 'user'}
					<label>
						User id
						<input class="input" type="text" bind:value={userId} data-testid="tokens-whose-user" />
					</label>
				{/if}
				<button type="submit" class="btn" data-testid="tokens-whose-show">Show</button>
			</form>
		{/if}

		{#if own}
			{#if tokens.created}
				<section class="created" aria-labelledby="{uid}-created" data-testid="token-created">
					<h2 id="{uid}-created" tabindex="-1" bind:this={createdHeading}>Copy your new token now</h2>
					<p class="warn" data-testid="token-warning">
						<strong>It will not be shown again.</strong> The Factory keeps only a hash of it. If you lose it, delete it and make
						another.
					</p>
					<div class="value">
						<label class="sr-only" for="{uid}-value">The value of the token “{tokens.created.name}”</label>
						<input
							id="{uid}-value"
							class="input"
							type="text"
							readonly
							value={tokens.created.token}
							bind:this={valueInput}
							onfocus={(event) => event.currentTarget.select()}
							data-testid="token-value"
						/>
						<button type="button" class="btn primary" onclick={copy} data-testid="token-copy">Copy</button>
					</div>
					<p class="status" role="status" data-testid="token-copied">
						{copied === 'copied' ? 'Copied to the clipboard.' : copied === 'failed' ? 'The clipboard cannot be used here: the token is selected, copy it with Ctrl+C.' : ''}
					</p>
					<p><button type="button" class="btn" onclick={done} data-testid="token-done">I have copied it</button></p>
				</section>
			{/if}

			<form class="make" onsubmit={create} novalidate aria-labelledby="{uid}-make" data-testid="token-form">
				<h2 id="{uid}-make">Make a token</h2>
				<div class="field">
					<label for="{uid}-name">Name</label>
					<input
						id="{uid}-name"
						class="input"
						type="text"
						maxlength="100"
						placeholder="What it is for, such as “deploy script”"
						bind:value={name}
						bind:this={nameInput}
						oninput={() => (refused = {})}
						aria-invalid={nameError ? 'true' : undefined}
						aria-describedby={nameError ? `${uid}-name-error` : undefined}
						data-testid="token-name"
					/>
					{#if nameError}<p class="field-error" id="{uid}-name-error" data-testid="token-name-error">{nameError}</p>{/if}
				</div>
				<fieldset class="field roles" aria-describedby="{uid}-roles-note{refused.role ? ` ${uid}-role-error` : ''}">
					<legend>Role</legend>
					<p class="hint" id="{uid}-roles-note">Each role includes those before it. You can give a token your roles only.</p>
					{#each myRoles as option (option)}
						<label class="choice">
							<input type="radio" name="{uid}-role" value={option} checked={chosenRole === option} onchange={() => (role = option)} data-testid="token-role-{option}" />
							{option}
							<span class="hint">({rolesUpTo(option).join(', ')})</span>
						</label>
					{/each}
					{#if refused.role}<p class="field-error" id="{uid}-role-error" role="alert" data-testid="token-role-error">{refused.role}</p>{/if}
				</fieldset>
				<div class="field days">
					<label for="{uid}-days">Expires after (days)</label>
					<input
						id="{uid}-days"
						class="input"
						type="number"
						inputmode="numeric"
						min="1"
						max={MOST_DAYS}
						value={daysText}
						oninput={(event) => (daysText = event.currentTarget.value)}
						bind:this={daysInput}
						aria-invalid={daysError ? 'true' : undefined}
						aria-describedby={daysError ? `${uid}-days-error` : undefined}
						data-testid="token-days"
					/>
					{#if daysError}<p class="field-error" id="{uid}-days-error" data-testid="token-days-error">{daysError}</p>{/if}
				</div>
				{#if refused.form}<p class="field-error" role="alert" data-testid="token-problem">{refused.form}</p>{/if}
				<p>
					<button type="submit" class="btn primary" aria-busy={tokens.creating ? 'true' : undefined} data-testid="token-create">
						{tokens.creating ? 'Making…' : 'Make token'}
					</button>
				</p>
			</form>
		{/if}

		<section class="list" aria-labelledby="{uid}-list">
			<h2 id="{uid}-list" tabindex="-1" bind:this={listHeading}>
				{own ? 'Your tokens' : whose === '*' ? "Everyone's tokens" : `Tokens of ${whose}`}
			</h2>
			{#if revokeProblem}
				<div class="problem" role="alert" data-testid="token-revoke-problem">
					<p>The token was not deleted: {describeProblem(revokeProblem)}</p>
					<button type="button" class="btn quiet small" onclick={() => (revokeProblem = undefined)}>Dismiss</button>
				</div>
			{/if}
			{#if tokens.problem}
				<div class="problem" role="alert" data-testid="tokens-problem">
					<p>The tokens cannot be read: {describeProblem(tokens.problem)}</p>
					<button type="button" class="btn small" onclick={() => tokens.load()}>Try again</button>
				</div>
			{:else if !tokens.loaded}
				<p class="note">Reading the tokens…</p>
			{:else if tokens.tokens.length === 0}
				<p class="note" data-testid="tokens-none">No token.</p>
			{:else}
				<table class="tokens" data-testid="tokens">
					<thead>
						<tr>
							<th scope="col">Name</th>
							{#if !own}<th scope="col">User</th>{/if}
							<th scope="col">Role</th>
							<th scope="col">Made</th>
							<th scope="col">Expires</th>
							<th scope="col">Last used</th>
							<th scope="col"><span class="sr-only">Actions</span></th>
						</tr>
					</thead>
					<tbody>
						{#each tokens.tokens as token (token.id)}
							<tr data-testid="token" data-id={token.id} data-expired={expired(token) ? '' : undefined}>
								<th scope="row" class="name">{token.name}</th>
								{#if !own}<td>{token.user.name}</td>{/if}
								<td>{highestRole(token.roles) ?? 'none'}</td>
								<td>{when(token.createdAt)}</td>
								<td>
									{when(token.expiresAt)}
									{#if expired(token)}<span class="word">expired</span>{/if}
								</td>
								<td>{when(token.lastUsedAt) ?? 'Never'}</td>
								<td>
									<button
										type="button"
										class="btn small"
										aria-label="Delete the token {token.name}"
										disabled={tokens.deleting === token.id}
										onclick={() => {
											asked = token;
											confirming = true;
										}}
										data-testid="token-revoke"
									>
										{tokens.deleting === token.id ? 'Deleting…' : 'Delete'}
									</button>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</section>
	</main>
</div>

<Confirm bind:open={confirming} title="Delete the token “{asked?.name ?? ''}”?" confirm="Delete" onconfirm={revoke} testid="confirm-revoke-token">
	<p>A request that carries it is refused from now on, and a stream opened with it is closed. This cannot be undone.</p>
</Confirm>

<style>
	.shell {
		min-height: 100dvh;
	}

	.top {
		display: flex;
		align-items: center;
		gap: 8px 18px;
		padding: 8px 16px;
		background: var(--surface);
		border-bottom: 1px solid var(--line);
	}

	.brand {
		display: inline-flex;
		align-items: center;
		gap: 8px;
		font-weight: 700;
		color: var(--ink);
		text-decoration: none;
	}

	.brand svg {
		color: var(--series);
	}

	.sub {
		font-weight: 500;
		color: var(--ink-2);
	}

	.spacer {
		flex: 1;
	}

	.page {
		display: flex;
		flex-direction: column;
		gap: 16px;
		max-width: 56rem;
		margin: 0 auto;
		padding: 20px 16px 40px;
	}

	h1 {
		font-size: 1.3rem;
	}

	h2 {
		margin-bottom: 8px;
		font-size: 1rem;
	}

	.note,
	.hint {
		font-size: 0.86rem;
		color: var(--ink-2);
	}

	.whose {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-end;
		gap: 8px 12px;
	}

	.whose label {
		display: flex;
		flex-direction: column;
		gap: 2px;
		font-size: 0.8rem;
		color: var(--ink-2);
	}

	.make,
	.created,
	.list {
		padding: 14px 16px;
		background: var(--surface);
		border: 1px solid var(--line);
		border-radius: var(--radius);
	}

	.make {
		display: flex;
		flex-direction: column;
		gap: 10px;
	}

	.created {
		display: flex;
		flex-direction: column;
		gap: 8px;
		border-color: var(--ink-2);
		box-shadow: inset 3px 0 0 var(--warn);
	}

	.warn {
		padding: 4px 8px;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.value {
		display: flex;
		gap: 6px;
	}

	.value .input {
		font-family: var(--mono);
	}

	.status {
		min-height: 1.2em;
		font-size: 0.84rem;
		color: var(--ink-2);
	}

	.field {
		display: flex;
		flex-direction: column;
		gap: 3px;
		max-width: 28rem;
	}

	.field > label,
	legend {
		font-size: 0.82rem;
		font-weight: 600;
	}

	.roles {
		margin: 0;
		padding: 0;
		border: 0;
	}

	.choice {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		font-size: 0.88rem;
	}

	.days {
		max-width: 12rem;
	}

	.field-error {
		padding: 2px 6px;
		font-size: 0.82rem;
		overflow-wrap: anywhere;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.input[aria-invalid='true'] {
		border-color: var(--bad);
	}

	.tokens {
		width: 100%;
		font-size: 0.86rem;
		border-collapse: collapse;
	}

	.tokens th,
	.tokens td {
		padding: 6px 8px;
		text-align: left;
		vertical-align: baseline;
		border-bottom: 1px solid var(--line);
	}

	.tokens thead th {
		font-size: 0.72rem;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.tokens .name {
		font-weight: 600;
		overflow-wrap: anywhere;
	}

	.word {
		margin-left: 4px;
		padding: 0 4px;
		font-size: 0.68rem;
		font-weight: 700;
		text-transform: uppercase;
		border: 1px solid var(--line-strong);
		border-radius: 3px;
	}

	.problem {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px 10px;
		margin-bottom: 8px;
		padding: 5px 8px;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
		overflow-wrap: anywhere;
	}
</style>
