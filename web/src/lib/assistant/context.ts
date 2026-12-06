// What the user is looking at when they send a message, so that "this flow"
// means something to the assistant: the route, the integration, the flow and
// the step it shows or has selected, and the tile filter when one is set.

import type { ChatContext, IntegrationState } from '../api/types.ts';
import { viewOf } from '../design/view.ts';

export interface Where {
	pathname: string;
	search: string;
}

export interface Filter {
	query: string;
	states: readonly IntegrationState[];
}

const DESIGN = /^\/i\/([^/]+)(?:\/f\/([^/]+))?\/?$/;

function decode(segment: string | undefined): string | undefined {
	if (segment === undefined) return undefined;
	try {
		return decodeURIComponent(segment);
	} catch {
		return segment;
	}
}

export function chatContext(where: Where, filter: Filter): ChatContext {
	const context: ChatContext = { route: where.pathname };

	const match = DESIGN.exec(where.pathname);
	if (match) {
		const view = viewOf({ id: decode(match[1]), flow: decode(match[2]) }, new URLSearchParams(where.search));
		context.integration = view.id;
		const flow = view.flow ?? view.select;
		if (flow) context.flow = flow;
		if (view.flow && view.step) context.step = view.step;
	}

	const query = filter.query.trim();
	if (query || filter.states.length > 0) {
		context.filter = {};
		if (query) context.filter.query = query;
		if (filter.states.length > 0) context.filter.states = [...filter.states];
	}
	return context;
}
