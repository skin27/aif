<script lang="ts">
	import { tick } from 'svelte';
	import Confirm from '#lib/components/design/Confirm.svelte';
	import MessageView from '#lib/components/assistant/MessageView.svelte';
	import { describeProblem } from '#lib/problem.ts';
	import type { ConversationScope } from '#lib/stores/assistant.svelte.ts';
	import { getAssistant, getSession } from '#lib/stores/context.ts';

	// The assistant, docked beside every view. What it holds lives in
	// AssistantStore, made once for the app: the dock of the next page shows
	// the same conversation, open or closed as it was, and a turn goes on
	// while the page changes. Only the owner of a conversation writes to it:
	// another user's (an admin reads them) and a sentinel run are read-only,
	// with whose it is named; a viewer reads and does not talk.
	const assistant = getAssistant();
	const signedIn = getSession();

	const status = $derived(assistant.status);
	const running = $derived(assistant.running);
	/** A turn of the open conversation runs, here or elsewhere: nothing is sent meanwhile. */
	const busy = $derived(assistant.busy);
	const session = $derived(assistant.session);
	const talkWhy = $derived(signedIn.why('operator', 'Talking with the assistant'));
	const isAdmin = $derived(signedIn.may('admin'));
	/** Why nothing can be written to the conversation shown; `undefined` when it can. */
	const readOnly = $derived.by(() => {
		if (session?.kind === 'sentinel') return 'A run of the sentinel: read-only, nobody writes to it.';
		if (session && !assistant.own(session)) return `${session.owner?.name ?? 'Another user'}'s conversation: read-only, only its owner writes to it.`;
		return talkWhy;
	});
	/** Whether the conversation shown may be deleted here: one's own, or for an admin a sentinel run. */
	const deletable = $derived(
		session !== undefined && !talkWhy && (assistant.own(session) || (isAdmin && session.kind === 'sentinel'))
	);
	const scopes = $derived<{ value: ConversationScope; label: string }[]>([
		{ value: 'mine', label: 'Mine' },
		...(isAdmin ? [{ value: 'everyone' as const, label: "Everyone's" }] : []),
		{ value: 'sentinel', label: 'Sentinel runs' }
	]);

	let log: HTMLElement | undefined = $state();
	let box: HTMLTextAreaElement | undefined = $state();
	let listOpen = $state(false);
	let confirmDelete = $state(false);
	/** Whether the view follows the stream: until the user scrolls up. */
	let follow = true;
	/** The box had the focus when the message went: it gets it back when the turn ends. */
	let refocus = false;

	function scrolled() {
		if (!log) return;
		follow = log.scrollHeight - log.scrollTop - log.clientHeight < 48;
	}

	$effect(() => {
		void assistant.revision;
		void assistant.messages;
		void assistant.interrupted;
		if (!log || !follow) return;
		void tick().then(() => {
			if (log && follow) log.scrollTop = log.scrollHeight;
		});
	});

	// The box had the focus and lost it by being disabled: it gets it back,
	// unless the user went on to something else meanwhile.
	$effect(() => {
		if (!busy && refocus) {
			refocus = false;
			void tick().then(() => {
				const active = document.activeElement;
				if (!active || active === document.body) box?.focus();
			});
		}
	});

	function send() {
		if (busy || readOnly || !assistant.input.trim()) return;
		refocus = document.activeElement === box;
		follow = true;
		void assistant.send(assistant.input);
	}

	function keydown(event: KeyboardEvent) {
		if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) {
			event.preventDefault();
			send();
		}
	}

	async function pick(id: string) {
		listOpen = false;
		follow = true;
		await assistant.pick(id);
	}

	function startNew() {
		listOpen = false;
		assistant.startNew();
		void tick().then(() => box?.focus());
	}

	const when = (iso: string) => {
		const date = new Date(iso);
		const today = new Date().toDateString() === date.toDateString();
		return today ? date.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' }) : date.toLocaleDateString('en-GB');
	};
</script>

<aside class="dock" class:open={assistant.open} aria-label="Assistant" data-testid="dock">
	<button
		type="button"
		class="toggle"
		aria-expanded={assistant.open}
		aria-controls="assistant-panel"
		onclick={() => (assistant.open = !assistant.open)}
		data-testid="dock-toggle"
	>
		<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
			<path
				d="M2.5 3.5h11a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1H8l-3.5 2.6V11.5h-2a1 1 0 0 1-1-1v-6a1 1 0 0 1 1-1z"
				fill="none"
				stroke="currentColor"
				stroke-width="1.6"
				stroke-linejoin="round"
			/>
		</svg>
		<span class="label">Assistant</span>
		{#if running}<span class="busy" aria-hidden="true"></span>{/if}
		<svg class="chevron" viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
			<path d="m6 3.5 4.5 4.5L6 12.5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
		</svg>
	</button>

	<div id="assistant-panel" class="panel" hidden={!assistant.open}>
		{#if !status}
			{#if assistant.statusProblem}
				<div class="problem" role="alert">
					<p>The assistant's status cannot be read: {describeProblem(assistant.statusProblem)}</p>
					<button type="button" class="btn small" onclick={() => assistant.load()}>Try again</button>
				</div>
			{:else}
				<p class="note">Asking the Factory about the assistant…</p>
			{/if}
		{:else if !status.available}
			<div class="unavailable" data-testid="assistant-unavailable">
				<p><strong>The assistant is not available.</strong></p>
				{#if status.reason}<p class="reason" data-testid="assistant-reason">{status.reason}</p>{/if}
				<button type="button" class="btn small" onclick={() => assistant.load()}>Ask again</button>
			</div>
			{#if assistant.problem}
				<div class="problem" role="alert" data-testid="send-problem" data-kind={assistant.problem.kind}>
					<p>{describeProblem(assistant.problem)}</p>
				</div>
			{/if}
		{:else}
			<div class="bar">
				<button
					type="button"
					class="btn small"
					onclick={startNew}
					disabled={running || Boolean(talkWhy)}
					title={talkWhy}
					data-testid="new-conversation">New conversation</button
				>
				<button
					type="button"
					class="btn quiet small"
					aria-expanded={listOpen}
					aria-controls="assistant-conversations"
					onclick={() => (listOpen = !listOpen)}
					disabled={running}
					data-testid="conversations-toggle"
				>
					Conversations
				</button>
				{#if session && deletable}
					<button
						type="button"
						class="btn quiet small"
						onclick={() => (confirmDelete = true)}
						disabled={running}
						aria-label="Delete this conversation"
						data-testid="delete-conversation"
					>
						Delete
					</button>
				{/if}
			</div>

			{#if listOpen}
				<div id="assistant-conversations" class="list">
					<div class="scopes" role="group" aria-label="Which conversations" data-testid="conversation-scopes">
						{#each scopes as option (option.value)}
							<button
								type="button"
								class="scope"
								aria-pressed={assistant.scope === option.value}
								onclick={() => assistant.showScope(option.value)}
								data-testid="scope-{option.value}">{option.label}</button
							>
						{/each}
					</div>
					<ul class="sessions" aria-label="Earlier conversations" data-testid="conversations">
						{#each assistant.sessions.slice(0, 20) as item (item.id)}
							<li>
								<button
									type="button"
									class="session"
									aria-current={item.id === session?.id ? 'true' : undefined}
									onclick={() => pick(item.id)}
									data-testid="conversation"
								>
									<span class="title">{item.title || 'Untitled conversation'}</span>
									{#if assistant.scope === 'everyone' && item.owner}<span class="when" data-testid="conversation-owner-name">{item.owner.name}</span>{/if}
									<span class="when">{when(item.updatedAt)}</span>
								</button>
							</li>
						{:else}
							<li class="note">{assistant.scope === 'sentinel' ? 'No run of the sentinel made a conversation yet.' : 'No conversation yet.'}</li>
						{/each}
					</ul>
				</div>
			{/if}

			{#if session && !assistant.own(session)}
				<p class="whose" data-testid="conversation-owner" data-kind={session.kind}>
					{session.kind === 'sentinel' ? 'A run of the sentinel' : `${session.owner?.name ?? 'Another user'}'s conversation`}
					<span class="tag">read-only</span>
				</p>
			{/if}

			<!-- svelte-ignore a11y_no_noninteractive_tabindex -->
			<section class="log" aria-label="Conversation" tabindex="0" bind:this={log} onscroll={scrolled} data-testid="conversation-log">
				{#if assistant.loading}
					<p class="note">Reading the conversation…</p>
				{:else if assistant.messages.length === 0}
					<div class="empty">
						<p>Ask about the fleet, an integration or a flow. The assistant sees what you look at.</p>
						<p class="hint">It can read, show and draft. It changes what runs only through a change request that you approve.</p>
					</div>
				{/if}
				{#each assistant.messages as message (message.id)}
					<MessageView {message} streaming={(running && assistant.turn?.messageId === message.id) || (busy && !running && message === assistant.messages.at(-1) && message.role === 'assistant' && !message.stopReason)} />
				{/each}
				{#if assistant.interrupted}
					<p class="interrupted" data-testid="interrupted">
						The stream was interrupted. This is what the Factory stored{session?.running ? '; the turn still runs there' : ''}.
					</p>
				{/if}
			</section>


			{#if assistant.problem}
				<div class="problem" role="alert" data-testid="send-problem" data-kind={assistant.problem.kind}>
					<p>{describeProblem(assistant.problem)}</p>
					{#if assistant.problem.kind === 'budget'}
						<button type="button" class="btn small" onclick={startNew}>New conversation</button>
					{/if}
				</div>
			{/if}

			<form
				class="compose"
				onsubmit={(event) => {
					event.preventDefault();
					send();
				}}
			>
				<label class="sr-only" for="assistant-input">Message the assistant</label>
				<textarea
					id="assistant-input"
					class="input"
					rows="2"
					maxlength="20000"
					placeholder={readOnly ? 'Read-only' : busy ? 'The assistant is answering…' : 'Ask the assistant'}
					bind:value={assistant.input}
					bind:this={box}
					onkeydown={keydown}
					disabled={busy || Boolean(readOnly)}
					aria-describedby="assistant-keys"
				></textarea>
				<button type="submit" class="btn" disabled={busy || Boolean(readOnly) || !assistant.input.trim()}>Send</button>
			</form>
			<p id="assistant-keys" class="meta">
				{#if readOnly}<span data-testid="compose-why">{readOnly}</span>{:else if busy && !running}<span data-testid="turn-elsewhere">A turn of this conversation runs; wait for it to end.</span>{:else}Enter sends, Shift+Enter is a new line.{/if}
				{#if session}<span class="tokens">{session.tokensUsed.toLocaleString('en-GB')} of {session.tokenBudget.toLocaleString('en-GB')} tokens</span>{/if}
			</p>
		{/if}
	</div>
</aside>

<!-- Outside the panel, so that a finished answer is announced while the dock is closed too. -->
<p class="sr-only" aria-live="polite" data-testid="announcement">{assistant.announcement}</p>

<Confirm
	bind:open={confirmDelete}
	title="Delete this conversation?"
	confirm="Delete"
	onconfirm={() => {
		if (session) void assistant.remove(session.id);
	}}
	testid="confirm-delete-conversation"
>
	<p>“{session?.title || 'Untitled conversation'}” and its messages are deleted. Its change requests stay.</p>
</Confirm>

<style>
	.dock {
		display: flex;
		flex-direction: column;
		width: 2.75rem;
		min-height: 0;
		background: var(--surface);
		border-left: 1px solid var(--line);
	}

	.dock.open {
		width: min(25rem, 90vw);
	}

	/* Narrow: the open dock lies over the view instead of squeezing it. */
	@media (max-width: 48rem) {
		.dock.open {
			position: absolute;
			top: 0;
			right: 0;
			bottom: 0;
			z-index: 6;
			box-shadow: -12px 0 24px rgb(0 0 0 / 0.35);
		}
	}

	.toggle {
		display: flex;
		flex: none;
		align-items: center;
		gap: 8px;
		width: 100%;
		height: 2.75rem;
		padding: 0 13px;
		font-size: 0.9rem;
		font-weight: 650;
		text-align: left;
		background: none;
		border: 0;
		border-bottom: 1px solid var(--line);
		cursor: pointer;
	}

	.toggle:hover {
		background: var(--raised);
	}

	.toggle:focus-visible {
		outline-offset: -3px;
	}

	.label {
		flex: 1;
	}

	.chevron {
		color: var(--ink-2);
	}

	.busy {
		width: 8px;
		height: 8px;
		border-radius: 50%;
		background: var(--series);
	}

	/* Collapsed: a rail with the icon; the name stays for screen readers. */
	.dock:not(.open) .label,
	.dock:not(.open) .chevron {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
	}

	.dock:not(.open) .busy {
		position: absolute;
		margin: -14px 0 0 14px;
	}

	.panel {
		display: flex;
		flex: 1;
		flex-direction: column;
		gap: 8px;
		min-height: 0;
		padding: 10px 11px 10px;
	}

	.panel[hidden] {
		display: none;
	}

	.note,
	.hint,
	.meta {
		font-size: 0.82rem;
		color: var(--ink-2);
	}

	.unavailable {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: 8px;
		padding: 10px;
		font-size: 0.88rem;
		border: 1px dashed var(--line-strong);
		border-radius: var(--radius-s);
	}

	.reason {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		color: var(--ink-2);
	}

	.bar {
		display: flex;
		flex-wrap: wrap;
		gap: 6px;
	}

	.list {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.scopes {
		display: flex;
		flex-wrap: wrap;
		gap: 4px;
	}

	.scope {
		height: 1.5rem;
		padding: 0 8px;
		font-size: 0.78rem;
		font-weight: 600;
		background: transparent;
		border: 1px solid var(--line);
		border-radius: 4px;
		cursor: pointer;
	}

	.scope[aria-pressed='true'] {
		border-color: var(--ink);
		box-shadow: inset 0 0 0 1px var(--ink);
	}

	.whose {
		display: flex;
		align-items: center;
		gap: 6px;
		padding: 4px 8px;
		font-size: 0.84rem;
		font-weight: 600;
		background: var(--well);
		border-left: 2px solid var(--line-strong);
		overflow-wrap: anywhere;
	}

	.tag {
		padding: 0 5px;
		font-size: 0.68rem;
		font-weight: 700;
		text-transform: uppercase;
		letter-spacing: 0.04em;
		color: var(--ink-2);
		border: 1px dashed var(--line-strong);
		border-radius: 3px;
	}

	.sessions {
		display: flex;
		flex-direction: column;
		gap: 2px;
		max-height: 14rem;
		padding: 4px;
		overflow-y: auto;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.session {
		display: flex;
		align-items: baseline;
		gap: 8px;
		width: 100%;
		padding: 4px 6px;
		font-size: 0.84rem;
		text-align: left;
		background: transparent;
		border: 1px solid transparent;
		border-radius: 4px;
		cursor: pointer;
	}

	.session:hover {
		border-color: var(--line-strong);
	}

	.session[aria-current='true'] {
		font-weight: 650;
		border-color: var(--line-strong);
	}

	.session .title {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.when {
		font-size: 0.76rem;
		color: var(--ink-2);
		white-space: nowrap;
	}

	.log {
		display: flex;
		flex: 1;
		flex-direction: column;
		gap: 12px;
		min-height: 0;
		padding: 2px 2px 6px;
		overflow-y: auto;
		overscroll-behavior: contain;
	}

	.log:focus-visible {
		outline-offset: -2px;
	}

	.empty {
		display: flex;
		flex-direction: column;
		gap: 6px;
		margin-top: 8px;
		font-size: 0.88rem;
		color: var(--ink-2);
	}

	.interrupted {
		padding: 5px 8px;
		font-size: 0.84rem;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.problem {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 6px 10px;
		padding: 5px 8px;
		font-size: 0.84rem;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
		overflow-wrap: anywhere;
	}

	.problem p {
		flex: 1;
		min-width: 10rem;
	}

	.compose {
		display: flex;
		align-items: flex-end;
		gap: 6px;
	}

	.compose textarea {
		flex: 1;
		min-width: 0;
		max-height: 10rem;
		font-family: var(--font);
		font-size: 0.88rem;
		resize: vertical;
	}

	.compose textarea:disabled {
		cursor: not-allowed;
	}

	.meta {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		gap: 2px 10px;
		font-size: 0.74rem;
	}

	.tokens {
		font-variant-numeric: tabular-nums;
	}
</style>
