<script lang="ts">
	import { tick } from 'svelte';
	import { ROLE_DOES, highestRole } from '#lib/roles.ts';
	import { getSession } from '#lib/stores/context.ts';

	// In the header of every view: who is signed in, with their highest role
	// (each role includes those before it). It opens a small menu: the
	// roles in words, the personal access tokens, and Sign out in `oidc`
	// mode. A disclosure, not an ARIA menu: Tab moves through it, Escape
	// closes it and gives the focus back to its button.
	const session = getSession();
	const uid = $props.id();

	const user = $derived(session.user);
	const role = $derived(highestRole(session.roles));

	let open = $state(false);
	let button: HTMLButtonElement | undefined = $state();
	let panel: HTMLElement | undefined = $state();

	async function toggle() {
		open = !open;
		if (open) {
			await tick();
			panel?.querySelector<HTMLElement>('a, button')?.focus();
		}
	}

	function close(refocus = true) {
		if (!open) return;
		open = false;
		if (refocus) button?.focus();
	}

	function keydown(event: KeyboardEvent) {
		if (event.key === 'Escape') {
			event.preventDefault();
			close();
		}
	}

	function focusout(event: FocusEvent) {
		const next = event.relatedTarget as Node | null;
		if (next && !panel?.contains(next) && next !== button) close(false);
	}

	function pointerdown(event: PointerEvent) {
		const target = event.target as Node;
		if (open && !panel?.contains(target) && !button?.contains(target)) close(false);
	}
</script>

<svelte:window onpointerdown={pointerdown} />

{#if user}
	<div class="user" data-testid="user-menu">
		<button
			type="button"
			class="who"
			aria-expanded={open}
			aria-controls="{uid}-panel"
			aria-label="Your account: {user.name}{role ? `, ${role}` : ''}"
			onclick={toggle}
			onkeydown={keydown}
			bind:this={button}
			data-testid="user-menu-button"
		>
			<svg viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
				<circle cx="8" cy="5.5" r="3" fill="none" stroke="currentColor" stroke-width="1.6" />
				<path d="M2.5 14c.6-3 2.8-4.5 5.5-4.5s4.9 1.5 5.5 4.5" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" />
			</svg>
			<span class="name" data-testid="user-name">{user.name}</span>
			{#if role}<span class="role" data-testid="user-role">{role}</span>{/if}
		</button>

		{#if open}
			<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
			<div class="panel" id="{uid}-panel" bind:this={panel} onkeydown={keydown} onfocusout={focusout} role="group" aria-label="Your account" data-testid="user-menu-panel">
				<p class="signed">
					{session.mode === 'open' ? 'Open mode: nobody signs in.' : 'Signed in as'}
					<strong>{user.name}</strong>{#if session.info?.user?.email}<span class="email">{session.info.user.email}</span>{/if}
				</p>
				{#if role}
					<p class="does" data-testid="user-roles">
						Your role is <strong>{role}</strong>: it {ROLE_DOES[role]}.
					</p>
				{/if}
				<ul class="items">
					<li><a class="item" href="/tokens" onclick={() => close(false)} data-testid="menu-tokens">Personal access tokens</a></li>
					{#if session.mode === 'oidc'}
						<li>
							<button type="button" class="item" onclick={() => session.signOut()} disabled={session.signingOut} data-testid="sign-out">
								{session.signingOut ? 'Signing out…' : 'Sign out'}
							</button>
						</li>
					{/if}
				</ul>
				{#if session.signOutError}
					<p class="problem" role="alert" data-testid="sign-out-error">{session.signOutError}</p>
				{/if}
			</div>
		{/if}
	</div>
{/if}

<style>
	.user {
		position: relative;
	}

	.who {
		display: inline-flex;
		align-items: center;
		gap: 6px;
		height: 2rem;
		max-width: 16rem;
		padding: 0 10px;
		font-size: 0.82rem;
		font-weight: 600;
		background: transparent;
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
		cursor: pointer;
	}

	.who:hover,
	.who[aria-expanded='true'] {
		border-color: var(--line-strong);
	}

	.name {
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.role {
		padding: 0 5px;
		font-size: 0.7rem;
		font-weight: 700;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--ink-2);
		border: 1px solid var(--line-strong);
		border-radius: 3px;
	}

	.panel {
		position: absolute;
		top: calc(100% + 6px);
		right: 0;
		z-index: 20;
		display: flex;
		flex-direction: column;
		gap: 8px;
		width: min(20rem, 90vw);
		padding: 10px 12px;
		font-size: 0.85rem;
		background: var(--surface);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius);
		box-shadow: 0 10px 24px rgb(0 0 0 / 0.3);
	}

	.signed {
		display: flex;
		flex-direction: column;
		color: var(--ink-2);
	}

	.signed strong {
		color: var(--ink);
		overflow-wrap: anywhere;
	}

	.email {
		font-size: 0.8rem;
	}

	.does {
		color: var(--ink-2);
	}

	.does strong {
		color: var(--ink);
	}

	.items {
		display: flex;
		flex-direction: column;
		gap: 2px;
		padding-top: 6px;
		border-top: 1px solid var(--line);
	}

	.item {
		display: block;
		width: 100%;
		padding: 5px 6px;
		font-weight: 600;
		color: var(--ink);
		text-align: left;
		text-decoration: none;
		background: transparent;
		border: 1px solid transparent;
		border-radius: 4px;
		cursor: pointer;
	}

	.item:hover {
		border-color: var(--line-strong);
	}

	.problem {
		padding: 6px 10px;
		color: var(--ink);
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}
</style>
