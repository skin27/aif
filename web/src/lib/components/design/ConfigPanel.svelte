<script lang="ts">
	import { getDesign } from '#lib/stores/context.ts';
	import FlowConfig from './FlowConfig.svelte';
	import GrantsSection from './GrantsSection.svelte';
	import ScalingSection from './ScalingSection.svelte';
	import SourceEditor from './SourceEditor.svelte';
	import StepConfig from './StepConfig.svelte';
	import TracingSection from './TracingSection.svelte';

	// Config: the form of a step, the facts of a flow, or the scaling, the
	// grants, the tracing and the source of the integration.
	const design = getDesign();

	const subject = $derived(design.subject);
	const flow = $derived(subject.kind === 'integration' ? undefined : design.flow(subject.flow));
	const step = $derived(subject.kind === 'step' ? design.step(subject.flow, subject.step) : undefined);
</script>

{#if subject.kind === 'step'}
	{#if step && flow}
		{#key `${flow.id}/${step.id}`}
			<StepConfig flow={flow.id} {step} />
		{/key}
	{:else if design.content.graph}
		<p class="note">The revision shown has no step “{subject.step}” in flow “{subject.flow}”.</p>
	{:else}
		<p class="note">Loading…</p>
	{/if}
{:else if subject.kind === 'flow'}
	{#if flow}
		<FlowConfig {flow} />
	{:else if design.content.graph}
		<p class="note">The revision shown has no flow “{subject.flow}”.</p>
	{:else}
		<p class="note">Loading…</p>
	{/if}
{:else}
	<ScalingSection />
	<GrantsSection />
	<TracingSection />
	<SourceEditor />
{/if}

<style>
	.note {
		color: var(--ink-2);
	}
</style>
