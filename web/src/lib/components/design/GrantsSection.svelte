<script lang="ts">
	import CapabilityList from '#lib/components/CapabilityList.svelte';
	import { getDesign } from '#lib/stores/context.ts';

	// What the deployed version's runtimes may touch: the grants of DIF's
	// sandbox, one per kind and target, for the whole runtime. Exactly the
	// capabilities of the deployed version, which the review of its change
	// showed; nothing else. A Factory before slice 6 sends none: nothing here.
	const design = getDesign();
	const uid = $props.id();

	const detail = $derived(design.integration.detail);
	const grants = $derived(Array.isArray(detail?.grants) ? detail.grants : undefined);
</script>

{#if detail && grants}
	<section class="grants" aria-labelledby="{uid}-title" data-testid="grants">
		<h3 id="{uid}-title">Sandbox grants</h3>
		<p class="note">
			Every runtime of v{detail.version} runs in DIF's sandbox with exactly these grants: it connects, listens, reads and
			writes files, and reads environment variables only as listed.
		</p>
		{#if grants.length === 0}
			<p class="note" data-testid="grants-none">None: it touches nothing outside its process.</p>
		{:else}
			<CapabilityList capabilities={grants} bare label="Grants of v{detail.version}" testid="grant-list" />
		{/if}
	</section>
{/if}

<style>
	.grants {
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

	.note {
		font-size: 0.82rem;
		color: var(--ink-2);
	}
</style>
