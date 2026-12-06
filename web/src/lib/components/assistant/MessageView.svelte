<script lang="ts">
	import type { ChatMessage } from '#lib/api/types.ts';
	import { STOP_REASON } from '#lib/stores/assistant.svelte.ts';
	import { getAssistant, getChanges } from '#lib/stores/context.ts';
	import ApprovalCard from './ApprovalCard.svelte';
	import Markdown from './Markdown.svelte';
	import ToolChip from './ToolChip.svelte';

	// One message: the user's (as text), the assistant's (its tool calls, its
	// Markdown, the change requests it proposed as approval cards, and why it
	// stopped when it did not just finish), or a note of the Factory.
	interface Props {
		message: ChatMessage;
		/** Whether this is the assistant's message of the turn that is running. */
		streaming?: boolean;
	}

	let { message, streaming = false }: Props = $props();

	const assistant = getAssistant();
	const changes = getChanges();

	const changeIds = $derived(message.role === 'assistant' ? assistant.changeIds(message) : []);
	const error = $derived(assistant.errorOf(message));

	// A card of a conversation read back from the Factory is asked for by its id.
	$effect(() => {
		for (const id of changeIds) changes.ensure(id);
	});
</script>

{#if message.role === 'user'}
	<div class="message user" data-testid="message" data-role="user">
		<span class="sr-only">You:</span>
		<p class="text">{message.text}</p>
	</div>
{:else if message.role === 'note'}
	<div class="message note" data-testid="message" data-role="note">
		<span class="who">
			<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
				<rect x="2" y="6" width="12" height="8" rx="1" fill="none" stroke="currentColor" stroke-width="1.6" /><path d="M5 6V3.5h6V6" fill="none" stroke="currentColor" stroke-width="1.6" />
			</svg>
			Factory
		</span>
		<p class="text">{message.text}</p>
	</div>
{:else}
	<div class="message assistant" data-testid="message" data-role="assistant" data-streaming={streaming ? '' : undefined} aria-busy={streaming}>
		<span class="sr-only">Assistant:</span>
		{#if message.toolCalls?.length}
			<ul class="tools" aria-label="Tool calls">
				{#each message.toolCalls as call (call.id)}
					<ToolChip {call} />
				{/each}
			</ul>
		{/if}
		{#if message.text}
			<Markdown source={message.text} />
		{:else if streaming}
			<p class="thinking">Thinking…</p>
		{/if}
		{#each changeIds as id (id)}
			{@const change = changes.get(id)}
			{#if change}
				<ApprovalCard {change} />
			{:else}
				<p class="thinking" data-testid="card-loading">Reading the change request…</p>
			{/if}
		{/each}
		{#if message.stopReason && message.stopReason !== 'end'}
			<p class="stopped" data-testid="stop-reason" data-reason={message.stopReason}>
				<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
					<path d="M8 1.8 15 14H1z" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" /><path d="M8 6.3v3.4M8 11.6v.4" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" />
				</svg>
				<span>{STOP_REASON[message.stopReason]}{#if error}{' '}{error}{/if}</span>
			</p>
		{/if}
	</div>
{/if}

<style>
	.message {
		display: flex;
		flex-direction: column;
		gap: 6px;
		font-size: 0.88rem;
	}

	.text {
		white-space: pre-wrap;
		overflow-wrap: anywhere;
	}

	.user {
		align-self: flex-end;
		max-width: 88%;
		padding: 6px 10px;
		background: var(--raised);
		border: 1px solid var(--line);
		border-radius: var(--radius) var(--radius) 2px var(--radius);
	}

	.note {
		padding: 6px 9px;
		font-size: 0.84rem;
		background: var(--well);
		border: 1px dashed var(--line-strong);
		border-radius: var(--radius-s);
	}

	.who {
		display: inline-flex;
		align-items: center;
		gap: 5px;
		font-size: 0.68rem;
		font-weight: 700;
		letter-spacing: 0.06em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.tools {
		display: flex;
		flex-direction: column;
		gap: 3px;
	}

	.thinking {
		color: var(--ink-2);
		font-style: italic;
	}

	.stopped {
		display: flex;
		align-items: baseline;
		gap: 6px;
		padding: 4px 8px;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
		overflow-wrap: anywhere;
	}

	.stopped svg {
		flex: none;
		align-self: center;
		color: var(--warn);
	}
</style>
