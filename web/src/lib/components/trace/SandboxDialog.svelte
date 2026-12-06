<script lang="ts">
	import { tick } from 'svelte';
	import { ApiError } from '#lib/api/client.ts';
	import type { Capability, Problem, SandboxRun } from '#lib/api/types.ts';
	import CapabilityList from '#lib/components/CapabilityList.svelte';
	import { describeProblem } from '#lib/problem.ts';
	import { getApi, getDesign } from '#lib/stores/context.ts';
	import { formatDuration } from '#lib/trace/list.ts';
	import { checkSandbox, sandboxStepSentence, type SandboxCheck, type SandboxPrefill } from '#lib/trace/forms.ts';

	// "Run in sandbox": one message of one's own through one flow of the
	// draft or of a version, in the workbench, never in a runtime, step by
	// step. Prefilled from an opened input when there is one. Its result is
	// labelled as a sandbox run everywhere it shows. A flow that reaches
	// outside its process cannot run here: its capabilities say why.
	interface Props {
		open: boolean;
		flow: string;
		prefill?: SandboxPrefill;
	}

	let { open = $bindable(), flow, prefill }: Props = $props();

	const api = getApi();
	const design = getDesign();
	const uid = $props.id();

	const flows = $derived(design.content.graph?.flows.map((node) => node.id) ?? [flow]);
	const versions = $derived(design.integration.versions);
	const draft = $derived(design.draft.draft);

	let dialog: HTMLDialogElement | undefined = $state();
	let firstField: HTMLSelectElement | undefined = $state();
	let resultBox: HTMLElement | undefined = $state();
	let chosenFlow = $state('');
	let revision = $state('');
	let headers = $state('');
	let body = $state('');
	let checked = $state<SandboxCheck>({ errors: {} });
	let running = $state(false);
	let run = $state.raw<SandboxRun>();
	let problem = $state.raw<Problem>();
	let needs = $state.raw<Capability[]>([]);

	/** Starts the form again from what it was opened with. */
	function fill() {
		chosenFlow = flow;
		revision = draft && !design.tracing ? 'draft' : String(design.shown.revision ?? versions[0]?.number ?? 'draft');
		headers = prefill?.headers ?? '';
		body = prefill?.body ?? '';
		checked = { errors: {} };
		run = undefined;
		problem = undefined;
		needs = [];
	}

	$effect(() => {
		if (!dialog) return;
		if (open && !dialog.open) {
			fill();
			dialog.showModal();
			void tick().then(() => firstField?.focus());
		} else if (!open && dialog.open) dialog.close();
	});

	async function submit(event: SubmitEvent) {
		event.preventDefault();
		if (running) return;
		checked = checkSandbox({ flow: chosenFlow, revision, headers, body });
		if (!checked.request) return;
		running = true;
		problem = undefined;
		needs = [];
		run = undefined;
		try {
			run = await api.runInSandbox(design.integration.id, checked.request);
		} catch (error) {
			problem = error instanceof ApiError ? error.problem : { title: 'The run could not be sent', status: 0, detail: String(error) };
			needs = problem.code === 'not-hermetic' ? (problem.capabilities ?? []) : [];
		} finally {
			running = false;
		}
		await tick();
		resultBox?.focus();
	}
</script>

<dialog bind:this={dialog} class="sandbox" onclose={() => (open = false)} aria-labelledby="{uid}-title" data-testid="sandbox-dialog">
	<header class="head">
		<h2 id="{uid}-title">Run in sandbox</h2>
		<span class="tag" data-testid="sandbox-label">Sandbox, not production</span>
	</header>
	<p class="quiet">
		The workbench runs one message through the flow under an empty sandbox. Nothing that runs is touched, and nothing is recorded.
	</p>

	<form class="form" onsubmit={submit} novalidate data-testid="sandbox-form">
		<div class="pair">
			<div class="field">
				<label for="{uid}-flow">Flow</label>
				<select id="{uid}-flow" class="input" bind:value={chosenFlow} bind:this={firstField} aria-invalid={checked.errors.flow ? 'true' : undefined} data-testid="sandbox-flow">
					{#each flows as id (id)}<option value={id}>{id}</option>{/each}
				</select>
				{#if checked.errors.flow}<p class="error">{checked.errors.flow}</p>{/if}
			</div>
			<div class="field">
				<label for="{uid}-revision">Of</label>
				<select id="{uid}-revision" class="input" bind:value={revision} aria-invalid={checked.errors.revision ? 'true' : undefined} data-testid="sandbox-revision">
					{#if draft}<option value="draft">The draft</option>{/if}
					{#each versions as version (version.number)}
						<option value={String(version.number)}>v{version.number}{version.deployed ? ', deployed' : ''}</option>
					{/each}
				</select>
				{#if checked.errors.revision}<p class="error">{checked.errors.revision}</p>{/if}
			</div>
		</div>
		{#if prefill}
			<p class="quiet" data-testid="sandbox-prefilled">Taken from the input that was opened.{#if prefill.left.length > 0} Not taken: {prefill.left.join(' ')}{/if}</p>
		{/if}
		<div class="field">
			<label for="{uid}-headers">Headers <span class="quiet">(one per line, Name: value)</span></label>
			<textarea id="{uid}-headers" class="input" rows="3" bind:value={headers} aria-invalid={checked.errors.headers ? 'true' : undefined} aria-describedby={checked.errors.headers ? `${uid}-headers-error` : undefined} data-testid="sandbox-headers"></textarea>
			{#if checked.errors.headers}<p class="error" id="{uid}-headers-error" data-testid="sandbox-headers-error">{checked.errors.headers}</p>{/if}
		</div>
		<div class="field">
			<label for="{uid}-body">Body</label>
			<textarea id="{uid}-body" class="input" rows="5" bind:value={body} aria-invalid={checked.errors.body ? 'true' : undefined} data-testid="sandbox-body"></textarea>
			{#if checked.errors.body}<p class="error">{checked.errors.body}</p>{/if}
		</div>
		<div class="actions">
			<button type="button" class="btn quiet" onclick={() => (open = false)} data-testid="sandbox-close">Close</button>
			<button type="submit" class="btn primary" disabled={running} aria-busy={running} data-testid="sandbox-run">{running ? 'Running…' : 'Run in sandbox'}</button>
		</div>
	</form>

	<div class="result" tabindex="-1" bind:this={resultBox} aria-live="polite">
		{#if problem}
			<div class="problem" role="alert" data-testid="sandbox-problem" data-code={problem.code}>
				{#if problem.code === 'not-hermetic'}
					<p><strong>This flow cannot run in the sandbox:</strong> its steps reach outside their process, which a sandbox run does not grant.</p>
					<CapabilityList capabilities={needs} label="What the flow needs" testid="sandbox-capabilities" />
				{:else}
					<p>{describeProblem(problem)}</p>
				{/if}
			</div>
		{/if}
		{#if run}
			<section class="run" aria-label="Sandbox run" data-testid="sandbox-result" data-status={run.status}>
				<p class="banner"><span class="tag">Sandbox run</span> Not production: the workbench ran it; no runtime was touched.</p>
				<p data-testid="sandbox-status">
					<strong>{run.status === 'ok' ? 'It went through' : 'It failed'}</strong>
					in flow <code>{run.flow}</code>{#if run.durationMs !== undefined}, {formatDuration(run.durationMs)}{/if}.
					{#if run.error}<span class="error-text" data-testid="sandbox-error">{run.error}</span>{/if}
				</p>
				{#if run.steps.length > 0}
					<ol class="steps" data-testid="sandbox-steps">
						{#each run.steps as step, index (index)}
							<li data-testid="sandbox-step" data-step={step.step} data-failed={step.error ? '' : undefined}>
								<code>{step.step}</code>
								<span class="quiet">{step.kind}{step.scheme ? ` · ${step.scheme}` : ''}{step.durationMs !== undefined ? ` · ${formatDuration(step.durationMs)}` : ''}</span>
								<span>{sandboxStepSentence(step)}</span>
							</li>
						{/each}
					</ol>
				{/if}
				{#if run.output}
					<h3>Output</h3>
					{#if run.output.headers && Object.keys(run.output.headers).length > 0}
						<ul class="out-headers" data-testid="sandbox-output-headers">
							{#each Object.entries(run.output.headers) as [name, value] (name)}
								<li><code>{name}</code>: <code>{typeof value === 'string' ? value : JSON.stringify(value)}</code></li>
							{/each}
						</ul>
					{/if}
					<pre class="text" data-testid="sandbox-output-body">{run.output.body ?? ''}</pre>
				{/if}
			</section>
		{/if}
	</div>
</dialog>

<style>
	.sandbox {
		width: min(46rem, 94vw);
		max-height: 90vh;
		padding: 16px 18px;
		color: var(--ink);
		background: var(--surface);
		border: 1px solid var(--line-strong);
		border-radius: var(--radius);
	}

	.sandbox::backdrop {
		background: rgb(0 0 0 / 0.45);
	}

	.head {
		display: flex;
		align-items: center;
		justify-content: space-between;
		gap: 10px;
	}

	h2 {
		font-size: 1.05rem;
	}

	h3 {
		margin: 6px 0 2px;
		font-size: 0.85rem;
	}

	.tag {
		padding: 1px 6px;
		font-size: 0.7rem;
		font-weight: 800;
		letter-spacing: 0.05em;
		text-transform: uppercase;
		border: 1px dashed var(--ink);
		border-radius: 3px;
	}

	.quiet {
		font-size: 0.82rem;
		color: var(--ink-2);
	}

	.form {
		display: flex;
		flex-direction: column;
		gap: 8px;
		margin-top: 8px;
	}

	.pair {
		display: flex;
		gap: 10px;
	}

	.field {
		display: flex;
		flex: 1;
		flex-direction: column;
		gap: 2px;
	}

	.field label {
		font-size: 0.82rem;
	}

	.input[aria-invalid='true'] {
		border-color: var(--bad);
		box-shadow: inset 2px 0 0 var(--bad);
	}

	.actions {
		display: flex;
		justify-content: flex-end;
		gap: 8px;
	}

	.result {
		margin-top: 10px;
	}

	.result:focus-visible {
		outline-offset: 4px;
	}

	.problem,
	.error {
		padding: 4px 8px;
		font-size: 0.84rem;
		overflow-wrap: anywhere;
		background: var(--bad-wash);
		border-left: 2px solid var(--bad);
	}

	.run {
		display: flex;
		flex-direction: column;
		gap: 6px;
		padding: 10px;
		border: 2px dashed var(--line-strong);
		border-radius: var(--radius-s);
	}

	.banner {
		display: flex;
		align-items: center;
		gap: 8px;
		font-weight: 600;
	}

	.error-text {
		display: block;
		font-family: var(--mono);
		font-size: 0.8rem;
		overflow-wrap: anywhere;
	}

	.steps {
		display: flex;
		flex-direction: column;
		gap: 3px;
		margin: 0;
		padding-left: 1.4em;
		font-size: 0.84rem;
	}

	.steps li {
		overflow-wrap: anywhere;
	}

	.steps li[data-failed] {
		font-weight: 600;
	}

	.out-headers {
		font-size: 0.82rem;
	}

	.text {
		max-height: 12rem;
		margin: 0;
		padding: 6px 8px;
		overflow: auto;
		font-family: var(--mono);
		font-size: 0.78rem;
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		background: var(--well);
		border: 1px solid var(--line);
		border-radius: var(--radius-s);
	}
</style>
