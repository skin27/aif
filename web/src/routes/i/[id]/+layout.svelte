<script lang="ts">
	import type { Snippet } from 'svelte';
	import { page } from '$app/state';
	import Scope from '#lib/components/design/Scope.svelte';

	let { children }: { children: Snippet } = $props();

	const id = $derived(page.params.id ?? '');
</script>

<!-- Another integration is another set of stores. -->
{#key id}
	<Scope {id}>
		{@render children()}
	</Scope>
{/key}
