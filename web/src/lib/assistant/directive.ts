// A UI directive of the assistant, applied as the user would: the filter
// through UiStore, as the search box and the state chips set it; `open` by
// going to the canvas, as a click on a tile and a flow does.

import type { UiDirective } from '../api/types.ts';
import { hrefOf } from '../design/view.ts';
import type { UiStore } from '../stores/ui.svelte.ts';

export interface DirectiveTarget {
	ui: Pick<UiStore, 'query' | 'states'>;
	/** The path of the page now. */
	where: () => string;
	/** Goes to a path of the app, as a link would; resolves when it is there. */
	navigate: (href: string) => Promise<void>;
}

export async function applyDirective(directive: UiDirective, target: DirectiveTarget): Promise<void> {
	if (directive.action === 'filterTiles') {
		// The tiles are on the main view: go there first, so that the filter
		// is written to its URL and not to a canvas's.
		if (target.where() !== '/') await target.navigate('/');
		target.ui.query = directive.filter?.query ?? '';
		target.ui.states = directive.filter?.states ?? [];
		return;
	}
	if (directive.action === 'open' && directive.integration) {
		const flow = directive.flow || undefined;
		await target.navigate(
			hrefOf({ id: directive.integration, flow, step: flow ? directive.step || undefined : undefined, tab: 'config' })
		);
	}
}
