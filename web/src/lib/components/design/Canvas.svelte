<script lang="ts" generics="N extends Node, E extends Edge">
	import { SvelteFlowProvider, type Edge, type Node } from '@xyflow/svelte';
	import CanvasView, { type CanvasProps } from './CanvasView.svelte';

	// The provider lets the view below use the viewport (fit, zoom) of its flow.
	let props: CanvasProps<N, E> = $props();
</script>

<SvelteFlowProvider>
	<CanvasView {...props} />
</SvelteFlowProvider>
