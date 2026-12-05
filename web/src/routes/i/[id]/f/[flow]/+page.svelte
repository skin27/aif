<script lang="ts">
	import { page } from '$app/state';
	import FlowCanvas from '#lib/components/design/FlowCanvas.svelte';

	const flow = $derived(page.params.flow ?? '');
</script>

<!-- Another flow is another canvas, laid out and fitted on its own. -->
{#key flow}
	<FlowCanvas {flow} />
{/key}
