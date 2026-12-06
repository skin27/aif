<script lang="ts">
	import { tick } from 'svelte';
	import { entrySentence, outcomeSentence, type ReplayFlow } from '#lib/trace/replay.svelte.ts';

	// A replay, as a person makes it: for Edit and replay the corrections
	// (headers set or removed, the body replaced), starting from the step's
	// input; then always the dry run first, in words; then Replay, which sends
	// the hash of that dry run; then what came of it, with a link to the new
	// execution. A correction made after the dry run asks for a new one.
	interface Props {
		replay: ReplayFlow;
		/** Headers of the input that cannot be corrected here, and why. */
		locked?: { name: string; why: string }[];
		/** The link to an execution of the integration. */
		hrefOf: (traceId: string) => string;
		onclose: () => void;
		/** Told once a replay was done. */
		onreplayed?: () => void;
	}

	let { replay, locked = [], hrefOf, onclose, onreplayed }: Props = $props();
	const uid = $props.id();

	const errors = $derived(replay.checked ? replay.errors : { headers: new Map<number, string>() });
	const plan = $derived(replay.plan?.report);
	const stale = $derived(plan !== undefined && !replay.planFresh);
	let outcomeBox: HTMLElement | undefined = $state();
	let planBox: HTMLElement | undefined = $state();
	let rows: HTMLElement | undefined = $state();

	async function dryRun(event: SubmitEvent) {
		event.preventDefault();
		if (await replay.dryRun()) {
			await tick();
			planBox?.focus();
		}
	}

	async function confirm() {
		if (!replay.canConfirm) return;
		if (await replay.confirm()) {
			onreplayed?.();
			await tick();
			outcomeBox?.focus();
		}
	}

	async function add() {
		const key = replay.addHeader();
		await tick();
		rows?.querySelector<HTMLInputElement>(`[data-key="${key}"] input[data-field="name"]`)?.focus();
	}
</script>

<section class="replay" aria-labelledby="{uid}-title" data-testid="replay-panel" data-edit={replay.edit ? '' : undefined}>
	<header class="head">
		<h4 id="{uid}-title">{replay.edit ? 'Edit and replay' : 'Replay'}</h4>
		<button type="button" class="btn quiet small" onclick={onclose} data-testid="replay-close">Close</button>
	</header>
	<p class="quiet" data-testid="replay-what">
		{replay.from
			? `It runs step ${replay.from} again on its input (state ${replay.state}), on its instance, as a new execution of the same message.`
			: `It continues the message after the step that made state ${replay.state}, on its instance, as a new execution of the same message.`}
		The dry run comes first; nothing is replayed before you confirm it.
	</p>

	<form class="form" onsubmit={dryRun} novalidate>
		{#if replay.edit}
			<fieldset class="headers">
				<legend>Headers, from the input</legend>
				<div class="rows" bind:this={rows} data-testid="replay-headers">
					{#each replay.headers as row (row.key)}
						{@const error = errors.headers.get(row.key)}
						<div class="row" data-key={row.key} data-testid="replay-header" data-name={row.name} data-removed={row.remove ? '' : undefined}>
							<input
								class="input name"
								aria-label="Header name"
								value={row.name}
								readonly={row.original !== undefined || row.masked}
								data-field="name"
								oninput={(event) => replay.setHeader(row.key, { name: event.currentTarget.value })}
							/>
							{#if row.remove}
								<span class="removed" data-testid="replay-header-removed">removed</span>
								<button type="button" class="btn quiet small" onclick={() => replay.setHeader(row.key, { remove: false })}>Keep</button>
							{:else}
								<input
									class="input value"
									aria-label="Value of {row.name || 'the new header'}"
									value={row.value}
									placeholder={row.masked ? 'masked: type a new value, or leave empty to keep it' : ''}
									aria-invalid={error ? 'true' : undefined}
									aria-describedby={error ? `${uid}-error-${row.key}` : undefined}
									data-field="value"
									oninput={(event) => replay.setHeader(row.key, { value: event.currentTarget.value })}
								/>
								<button type="button" class="btn quiet small" aria-label="Remove {row.name || 'this header'}" onclick={() => replay.dropHeader(row.key)} data-testid="replay-header-remove">Remove</button>
							{/if}
							{#if error}<p class="error" id="{uid}-error-{row.key}" data-testid="replay-header-error">{error}</p>{/if}
						</div>
					{/each}
				</div>
				<button type="button" class="btn small" onclick={add} data-testid="replay-header-add">Add a header</button>
				{#if locked.length > 0}
					<ul class="locked" data-testid="replay-locked">
						{#each locked as entry (entry.name)}
							<li><code>{entry.name}</code>: {entry.why}</li>
						{/each}
					</ul>
				{/if}
			</fieldset>

			<fieldset class="body">
				<legend>Body</legend>
				{#if replay.body === undefined}
					<p class="quiet">The body stays as it was.</p>
					<button type="button" class="btn small" onclick={() => replay.replaceBody()} data-testid="replay-body-replace">Replace the body</button>
					{#if replay.originalBody === undefined}
						<p class="quiet">The body shown is not whole text (cut, left out or binary): a replacement starts empty and replaces all of it.</p>
					{/if}
				{:else}
					<label for="{uid}-body" class="quiet">The text that replaces the body: it is sent as text, starting from the body's raw text</label>
					<textarea id="{uid}-body" class="input" rows="6" bind:value={replay.body} aria-invalid={errors.body ? 'true' : undefined} data-testid="replay-body"></textarea>
					{#if errors.body}<p class="error">{errors.body}</p>{/if}
					<button type="button" class="btn quiet small" onclick={() => replay.keepBody()} data-testid="replay-body-keep">Keep the body as it was</button>
				{/if}
			</fieldset>
			{#if errors.form}<p class="error" role="alert">{errors.form}</p>{/if}
		{/if}

		<div class="actions">
			<button type="submit" class="btn" aria-busy={replay.phase === 'planning'} disabled={replay.phase === 'planning' || replay.phase === 'replaying'} data-testid="replay-dry-run">
				{replay.phase === 'planning' ? 'Planning…' : plan ? 'Dry run again' : 'Dry run'}
			</button>
		</div>
	</form>

	{#if replay.problem}
		<p class="error" role="alert" data-testid="replay-problem" data-code={replay.problemCode}>{replay.problem}</p>
	{/if}

	{#if plan}
		<div class="plan" tabindex="-1" bind:this={planBox} data-testid="replay-plan" data-stale={stale ? '' : undefined}>
			<h5>The dry run</h5>
			{#if stale}
				<p class="warn" role="status" data-testid="replay-stale">The corrections changed after this dry run: make it again before you replay.</p>
			{/if}
			<p data-testid="replay-entry">{entrySentence(plan.item)}</p>
			{#if plan.item.warnings?.length}
				<ul class="warnings" data-testid="replay-warnings">
					{#each plan.item.warnings as warning, index (index)}
						<li><span class="word">warning</span> {warning}</li>
					{/each}
				</ul>
			{/if}
			{#if plan.item.skipped}
				<p class="warn" data-testid="replay-skipped"><span class="word">skipped</span> {plan.item.skipped}</p>
			{/if}
			{#if plan.item.error}
				<p class="error" data-testid="replay-error"><span class="word">cannot replay</span> {plan.item.error}</p>
			{:else if !stale && replay.phase !== 'done'}
				<p class="quiet">Nothing was replayed yet.</p>
			{/if}
			{#if replay.phase !== 'done' && !stale && replay.refusal}
				<p class="warn" data-testid="replay-not-offered">No replay: {replay.refusal}</p>
			{:else if replay.phase !== 'done'}
				<div class="actions">
					<button
						type="button"
						class="btn primary"
						aria-disabled={!replay.canConfirm ? 'true' : undefined}
						aria-busy={replay.phase === 'replaying'}
						onclick={confirm}
						data-testid="replay-confirm"
					>
						{replay.phase === 'replaying' ? 'Replaying…' : 'Replay'}
					</button>
				</div>
			{/if}
		</div>
	{/if}

	{#if replay.outcome}
		<div class="outcome" tabindex="-1" bind:this={outcomeBox} role="status" data-testid="replay-outcome" data-outcome={replay.outcome.item.outcome}>
			<p><strong>{outcomeSentence(replay.outcome)}</strong></p>
			{#if replay.outcome.item.traceId}
				<p><a href={hrefOf(replay.outcome.item.traceId)} data-testid="replay-open-new">Open the new execution</a></p>
			{/if}
			<button type="button" class="btn quiet small" onclick={() => replay.again()} data-testid="replay-again">Replay again</button>
		</div>
	{/if}
</section>

<style>
	.replay {
		display: flex;
		flex-direction: column;
		gap: 8px;
		padding: 10px 12px;
		background: var(--surface);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius);
	}

	.replay .btn {
		align-self: flex-start;
	}

	.head {
		display: flex;
		align-items: center;
		justify-content: space-between;
	}

	h4 {
		margin: 0;
		font-size: 0.95rem;
	}

	h5 {
		margin: 0 0 4px;
		font-size: 0.72rem;
		font-weight: 700;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		color: var(--ink-2);
	}

	.quiet {
		font-size: 0.82rem;
		color: var(--ink-2);
	}

	.form {
		display: flex;
		flex-direction: column;
		gap: 8px;
	}

	fieldset {
		display: flex;
		flex-direction: column;
		gap: 6px;
		margin: 0;
		padding: 8px 10px;
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	legend {
		padding: 0 4px;
		font-size: 0.8rem;
		font-weight: 650;
	}

	.rows {
		display: flex;
		flex-direction: column;
		gap: 4px;
	}

	.row {
		display: grid;
		grid-template-columns: minmax(7rem, 12rem) minmax(0, 1fr) auto;
		align-items: center;
		gap: 4px 6px;
	}

	.row .error {
		grid-column: 1 / -1;
	}

	.row[data-removed] .name {
		text-decoration: line-through;
	}

	.removed {
		font-size: 0.8rem;
		font-style: italic;
		color: var(--ink-2);
	}

	.input[aria-invalid='true'] {
		border-color: var(--bad);
		box-shadow: inset 2px 0 0 var(--bad);
	}

	.locked {
		font-size: 0.8rem;
		color: var(--ink-2);
	}

	.actions {
		display: flex;
		gap: 8px;
	}

	.plan,
	.outcome {
		display: flex;
		flex-direction: column;
		gap: 5px;
		padding: 8px 10px;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}

	.plan[data-stale] {
		border-style: dashed;
	}

	.warnings {
		display: flex;
		flex-direction: column;
		gap: 2px;
	}

	.warn {
		padding: 3px 7px;
		background: var(--warn-wash);
		border-left: 2px solid var(--warn);
	}

	.error {
		padding: 3px 7px;
		font-size: 0.82rem;
		overflow-wrap: anywhere;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.word {
		padding: 0 4px;
		font-size: 0.66rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px solid var(--ink-2);
		border-radius: 3px;
	}
</style>
