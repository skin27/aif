<script lang="ts">
	import type { InstanceState } from '#lib/api/types.ts';
	import { formatWhen } from '#lib/format.ts';
	import {
		INSTANCE_STATE_LABEL,
		progressSentence,
		rolloutOf,
		rolloutProgress,
		sortInstances
	} from '#lib/scaling.ts';
	import { getDesign, getFleet } from '#lib/stores/context.ts';

	// Instances: every instance of the integration (a process, or a pod in
	// Kubernetes), newest version first, with its state, version, node, start
	// time, restarts and reason. They run the whole integration, whatever is
	// selected. The list is the detail's, read again when the stream says the
	// integration changed.
	const design = getDesign();
	const fleet = getFleet();

	const id = $derived(design.integration.id);
	const detail = $derived(design.integration.detail);
	const summary = $derived(fleet.get(id) ?? detail);
	const instances = $derived(sortInstances(detail?.instances ?? []));
	const rollout = $derived(fleet.rollout(id) ?? rolloutOf(detail));
	const progress = $derived(rolloutProgress(rollout, summary?.replicas, detail?.instances));

	const SHAPE: Record<InstanceState, string> = {
		ready: 'M8 2.5a5.5 5.5 0 1 1 0 11 5.5 5.5 0 0 1 0-11z',
		starting: 'M8 2.5a5.5 5.5 0 0 1 5.5 5.5',
		unready: 'M8 2.2 14.2 13.5H1.8z',
		unreachable: 'M2.5 8h11',
		exited: 'M5.1 1h5.8L15 5.1v5.8L10.9 15H5.1L1 10.9V5.1z'
	};
</script>

{#if design.subject.kind !== 'integration'}
	<p class="note" data-testid="instances-whole">Instances run the whole integration, not one {design.subject.kind}.</p>
{/if}

{#if !detail}
	<p class="note">{design.integration.problem ? 'The integration cannot be read.' : 'Loading…'}</p>
{:else}
	<p class="sum" data-testid="instances-ready">
		{#if summary}
			<strong>{summary.replicas.ready} of {summary.replicas.desired}</strong> ready
		{/if}
		<span class="note">· {instances.length} {instances.length === 1 ? 'instance' : 'instances'} listed</span>
	</p>
	{#if progress}
		<p class="rolling" role="status" data-testid="instances-rollout">{progressSentence(progress)}</p>
	{/if}

	{#if instances.length === 0}
		<p class="note" data-testid="instances-none">No instance runs.</p>
	{:else}
		<ul class="list" data-testid="instances">
			{#each instances as instance (instance.id)}
				<li
					data-testid="instance"
					data-id={instance.id}
					data-state={instance.state}
					data-version={instance.version}
					data-new={progress && instance.version === progress.to ? '' : undefined}
				>
					<div class="line">
						<code class="id" title={instance.id}>{instance.id}</code>
						<span class="state" data-state={instance.state} data-testid="instance-state">
							<svg viewBox="0 0 16 16" width="12" height="12" aria-hidden="true">
								{#if instance.state === 'starting'}
									<circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="2" opacity="0.3" />
									<path d={SHAPE.starting} fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
								{:else if instance.state === 'unready'}
									<path d={SHAPE.unready} fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round" />
								{:else if instance.state === 'unreachable'}
									<circle cx="8" cy="8" r="5.5" fill="none" stroke="currentColor" stroke-width="1.8" stroke-dasharray="2.5 2" />
								{:else}
									<path d={SHAPE[instance.state]} fill="currentColor" />
								{/if}
							</svg>
							{INSTANCE_STATE_LABEL[instance.state]}
						</span>
					</div>
					<dl class="facts">
						<div>
							<dt>Version</dt>
							<dd data-testid="instance-version">
								{instance.version !== undefined ? `v${instance.version}` : '–'}
								{#if progress && instance.version === progress.to}<span class="new">new</span>{/if}
							</dd>
						</div>
						<div>
							<dt>Node</dt>
							<dd data-testid="instance-node">{instance.node ?? '–'}</dd>
						</div>
						<div>
							<dt>Started</dt>
							<dd data-testid="instance-started">
								{#if instance.startedAt}
									<time datetime={instance.startedAt}>{formatWhen(new Date(instance.startedAt))}</time>
								{:else}–{/if}
							</dd>
						</div>
						<div>
							<dt>Restarts</dt>
							<dd data-testid="instance-restarts">{instance.restarts}</dd>
						</div>
					</dl>
					{#if instance.reason}
						<!-- A runtime's words: text, never markup. -->
						<p class="reason" data-testid="instance-reason">{instance.reason}</p>
					{/if}
				</li>
			{/each}
		</ul>
	{/if}
{/if}

<style>
	.note {
		font-size: 0.85rem;
		color: var(--ink-2);
	}

	.sum {
		margin-bottom: 6px;
		font-size: 0.88rem;
		font-variant-numeric: tabular-nums;
	}

	.rolling {
		margin-bottom: 8px;
		padding: 3px 8px;
		font-size: 0.84rem;
		border-left: 2px dashed var(--series);
	}

	.list {
		display: flex;
		flex-direction: column;
		gap: 6px;
	}

	.list li {
		display: flex;
		flex-direction: column;
		gap: 4px;
		padding: 7px 9px;
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.list li[data-new] {
		border-color: var(--line-strong);
		box-shadow: inset 3px 0 0 var(--series);
	}

	.line {
		display: flex;
		align-items: baseline;
		justify-content: space-between;
		gap: 8px;
		min-width: 0;
	}

	.id {
		overflow: hidden;
		font-size: 0.8rem;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.state {
		display: inline-flex;
		flex: none;
		align-items: center;
		gap: 4px;
		font-size: 0.8rem;
		font-weight: 600;
	}

	.state svg {
		color: var(--idle);
	}

	.state[data-state='ready'] svg {
		color: var(--ok);
	}

	.state[data-state='unready'] svg,
	.state[data-state='unreachable'] svg {
		color: var(--warn);
	}

	.state[data-state='exited'] svg {
		color: var(--bad);
	}

	.facts {
		display: grid;
		grid-template-columns: repeat(4, auto);
		justify-content: start;
		gap: 2px 14px;
	}

	dt {
		font-size: 0.68rem;
		letter-spacing: 0.04em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	dd {
		margin: 0;
		font-size: 0.82rem;
		font-variant-numeric: tabular-nums;
		white-space: nowrap;
	}

	.new {
		margin-left: 3px;
		padding: 0 4px;
		font-size: 0.66rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--ink);
		border-radius: 3px;
	}

	.reason {
		padding: 3px 7px;
		font-size: 0.8rem;
		overflow-wrap: anywhere;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}
</style>
