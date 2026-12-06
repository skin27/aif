<script lang="ts">
	import type { FlowNode } from '#lib/api/types.ts';
	import SandboxDialog from '#lib/components/trace/SandboxDialog.svelte';
	import { display } from '#lib/design/form.ts';
	import { getSession } from '#lib/stores/context.ts';

	// A flow's facts and options, read-only in this slice, and a run of it in
	// the workbench's sandbox with a message of one's own.
	interface Props {
		flow: FlowNode;
	}

	let { flow }: Props = $props();

	const options = $derived(Object.entries(flow.options ?? {}));
	const session = getSession();
	const sandboxWhy = $derived(session.why('operator', 'Running a flow in the sandbox'));
	let sandboxOpen = $state(false);
</script>

<dl class="facts" data-testid="flow-config">
	<div>
		<dt>Name</dt>
		<dd>{flow.name ?? '—'}</dd>
	</div>
	<div>
		<dt>Id</dt>
		<dd><code>{flow.id}</code></dd>
	</div>
	<div>
		<dt>Entry flow</dt>
		<dd data-testid="flow-entry">
			{flow.entry ? 'Yes: it takes messages from outside the integration' : 'No: it takes messages from another flow'}
		</dd>
	</div>
	<div>
		<dt>Steps</dt>
		<dd>{flow.steps.length}{flow.source ? `, source ${flow.source}` : ''}</dd>
	</div>
</dl>

<h3>Options</h3>
{#if options.length === 0}
	<p class="note">The flow sets no options.</p>
{:else}
	<dl class="facts">
		{#each options as [name, value] (name)}
			<div>
				<dt><code>{name}</code></dt>
				<dd><code>{display(value)}</code></dd>
			</div>
		{/each}
	</dl>
{/if}
<p class="note">The options of a flow are read-only in this slice; change them in the source of the integration.</p>

<h3>Try it</h3>
{#if sandboxWhy}
	<p class="note" data-testid="sandbox-denied">{sandboxWhy}</p>
{:else}
	<p class="note">Run one message of your own through this flow in the workbench's sandbox: nothing that runs is touched.</p>
	<p><button type="button" class="btn small" onclick={() => (sandboxOpen = true)} data-testid="flow-run-sandbox">Run in sandbox</button></p>
	<SandboxDialog bind:open={sandboxOpen} flow={flow.id} />
{/if}

<style>
	.facts {
		display: flex;
		flex-direction: column;
		gap: 8px;
		margin-bottom: 14px;
	}

	dt {
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--ink-2);
	}

	dd {
		margin: 0;
		overflow-wrap: anywhere;
	}

	h3 {
		margin: 14px 0 6px;
		font-size: 0.9rem;
	}

	.note {
		font-size: 0.85rem;
		color: var(--ink-2);
	}
</style>
