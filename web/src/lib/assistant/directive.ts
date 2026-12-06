// A UI directive of the assistant, applied as the user would: the filter
// through UiStore, as the search box and the state chips set it; `open` by
// going to the canvas, as a click on a tile and a flow does. Whether one is
// applied at once or offered as a button is AssistantStore's decision.

import type { IntegrationState, UiDirective } from '../api/types.ts';
import { hrefOf } from '../design/view.ts';
import { STATE_LABEL } from '../states.ts';
import type { UiStore } from '../stores/ui.svelte.ts';

export interface DirectiveTarget {
	ui: Pick<UiStore, 'query' | 'states'>;
	/** The path of the page now. */
	where: () => string;
	/** Goes to a path of the app, as a link would; resolves when it is there, or when it was refused. */
	navigate: (href: string) => Promise<void>;
}

/** Whether applying the directive leaves the page it is on. */
export function navigates(directive: UiDirective, where: string): boolean {
	return directive.action === 'open' || where !== '/';
}

export async function applyDirective(directive: UiDirective, target: DirectiveTarget): Promise<void> {
	if (directive.action === 'filterTiles') {
		// The tiles are on the main view: go there first, so that the filter
		// is written to its URL and not to a canvas's.
		if (target.where() !== '/') {
			await target.navigate('/').catch(() => {});
			// The navigation was refused (the user chose to stay): the filter is not written here.
			if (target.where() !== '/') return;
		}
		target.ui.query = directive.filter?.query ?? '';
		target.ui.states = directive.filter?.states ?? [];
		return;
	}
	if (directive.action === 'open' && directive.integration) {
		await target.navigate(hrefOfOpen(directive, directive.integration)).catch(() => {});
	}
}

function hrefOfOpen(directive: UiDirective, integration: string): string {
	const flow = directive.flow || undefined;
	return hrefOf({ id: integration, flow, step: flow ? directive.step || undefined : undefined, tab: 'config' });
}

function statesInWords(states: readonly IntegrationState[]): string {
	const words = states.map((state) => STATE_LABEL[state].toLowerCase());
	return words.length <= 1 ? (words[0] ?? '') : `${words.slice(0, -1).join(', ')} or ${words.at(-1)}`;
}

/**
 * What a directive does, as the label of the button that offers it:
 * "Show failed integrations", "Open the flow intake of Orders intake".
 * `nameOf` gives the name of an integration when the page knows it.
 */
export function directiveLabel(directive: UiDirective, nameOf: (id: string) => string | undefined = () => undefined): string {
	if (directive.action === 'filterTiles') {
		const states = directive.filter?.states ?? [];
		const query = directive.filter?.query?.trim();
		if (states.length === 0 && !query) return 'Show every integration';
		const kind = states.length > 0 ? `${statesInWords(states)} integrations` : 'integrations';
		return query ? `Show ${kind} matching “${query}”` : `Show ${kind}`;
	}
	const id = directive.integration ?? '';
	const name = nameOf(id) ?? id;
	if (directive.flow && directive.step) return `Open the step ${directive.step} of ${directive.flow} in ${name}`;
	if (directive.flow) return `Open the flow ${directive.flow} of ${name}`;
	return `Open ${name}`;
}
