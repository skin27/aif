<script lang="ts">
	import type { Problem, TracingProfile } from '#lib/api/types.ts';
	import { describeProblem } from '#lib/problem.ts';
	import { getDesign, getSession } from '#lib/stores/context.ts';
	import { PROFILES, PROFILE_LABEL, PROFILE_MEANING, instanceHistory, profileWarning, spanText } from '#lib/trace/forms.ts';
	import { formatBytes } from '#lib/trace/list.ts';

	// Tracing of the integration: what its runtimes record in their message
	// history (the profile, which an operator sets, warned that setting it
	// restarts the runtimes), and per instance how far back its history goes,
	// its size, and whether recording stopped.
	const design = getDesign();
	const session = getSession();
	const uid = $props.id();

	const tracing = $derived(design.integration.detail?.tracing);
	const denied = $derived(session.why('operator', 'Changing the trace profile'));
	const busy = $derived(design.integration.settingTracing);

	/** What is picked; `undefined` while it follows the Factory. */
	let picked = $state<TracingProfile>();
	const value = $derived(picked ?? tracing?.profile ?? 'all');
	const warning = $derived(profileWarning(tracing?.profile, value));
	let problem = $state.raw<Problem>();
	let done = $state(false);
	let now = $state(new Date());

	$effect(() => {
		const timer = setInterval(() => (now = new Date()), 30_000);
		return () => clearInterval(timer);
	});

	async function save(event: SubmitEvent) {
		event.preventDefault();
		if (denied || busy || !warning) return;
		problem = undefined;
		done = false;
		const refused = await design.integration.setTracing(value);
		if (!design.alive) return;
		if (refused) {
			problem = refused;
			return;
		}
		picked = undefined;
		done = true;
	}
</script>

{#if tracing}
	<section class="tracing" aria-labelledby="{uid}-title" data-testid="tracing">
		<h3 id="{uid}-title">Tracing</h3>
		<p class="note">
			What the runtimes record in their message history, for Trace mode. Each instance keeps at most {formatBytes(tracing.maxBytes)}
			for {spanText(tracing.retentionMs)}; a value larger than {formatBytes(tracing.maxValueBytes)} is recorded as left out, and a message with such a value cannot be replayed.
		</p>

		<form class="form" onsubmit={save} data-testid="tracing-form">
			{#if denied}<p class="note" data-testid="tracing-denied">{denied}</p>{/if}
			<label for="{uid}-profile">Trace profile</label>
			<select
				id="{uid}-profile"
				class="input"
				value={value}
				disabled={Boolean(denied)}
				aria-describedby="{uid}-meaning{warning ? ` ${uid}-warning` : ''}"
				onchange={(event) => {
					picked = event.currentTarget.value as TracingProfile;
					done = false;
					problem = undefined;
				}}
				data-testid="tracing-profile"
			>
				{#each PROFILES as profile (profile)}
					<option value={profile}>{PROFILE_LABEL[profile]}{profile === tracing.profile ? ' (now)' : ''}</option>
				{/each}
			</select>
			<p class="note" id="{uid}-meaning">{PROFILE_MEANING[value]}</p>
			{#if warning}
				<p class="warning" id="{uid}-warning" data-testid="tracing-warning">{warning}</p>
			{/if}
			{#if problem}<p class="error" role="alert" data-testid="tracing-problem">{describeProblem(problem)}</p>{/if}
			{#if !denied}
				<div class="actions">
					<button
						type="submit"
						class="btn small"
						aria-disabled={!warning || busy ? 'true' : undefined}
						aria-busy={busy ? 'true' : undefined}
						data-testid="tracing-save">{busy ? 'Setting…' : 'Set the profile'}</button
					>
					<span class="done" role="status" data-testid="tracing-done">{done ? 'Profile set: the runtimes restart with it.' : ''}</span>
				</div>
			{/if}
		</form>

		<h4>Per instance</h4>
		{#if tracing.instances.length === 0}
			<p class="note" data-testid="tracing-no-instances">No instance runs, so none keeps a history now.</p>
		{:else}
			<ul class="instances" data-testid="tracing-instances">
				{#each tracing.instances as instance (instance.instance)}
					<li data-testid="tracing-instance" data-instance={instance.instance} data-failed={instance.failed ? '' : undefined}>
						<code>{instance.instance}</code>
						{#if instance.failed}<span class="word" data-testid="tracing-failed">recording stopped</span>{/if}
						<span class="note">{instanceHistory(instance, tracing, now)}</span>
					</li>
				{/each}
			</ul>
		{/if}
	</section>
{/if}

<style>
	.tracing {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding-bottom: 12px;
		margin-bottom: 12px;
		border-bottom: 1px solid var(--line);
	}

	h3 {
		margin: 0;
		font-size: 0.9rem;
	}

	h4 {
		margin: 4px 0 0;
		font-size: 0.8rem;
	}

	.note {
		font-size: 0.82rem;
		color: var(--ink-2);
	}

	.form {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.form label {
		font-size: 0.78rem;
		color: var(--ink-2);
	}

	.warning {
		padding: 3px 8px;
		font-size: 0.82rem;
		font-weight: 600;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.error {
		padding: 2px 6px;
		font-size: 0.8rem;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.actions {
		display: flex;
		align-items: center;
		gap: 6px;
		margin-top: 4px;
	}

	.done {
		font-size: 0.8rem;
		color: var(--ink-2);
	}

	.instances {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.instances li {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: 2px 6px;
		padding: 5px 7px;
		overflow-wrap: anywhere;
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.word {
		padding: 0 4px;
		font-size: 0.66rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--ink);
		border-radius: 3px;
	}
</style>
