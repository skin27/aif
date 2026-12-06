// Where the design view is, read from and written to the URL, so that a link
// reproduces the view: the integration, the flow canvas (a path segment),
// what is selected, the sidebar tab and the revision shown.
//
//   /i/orders                         the integration canvas, the integration selected
//   /i/orders?select=intake           ... with the flow intake selected
//   /i/orders/f/intake                the flow canvas of intake, the flow selected
//   /i/orders/f/intake?step=tick      ... with the step tick selected
//   &tab=stats                        the sidebar tab (config is the default)
//   &rev=3                            a version instead of the default (the draft, else the latest)

import type { Revision } from '../api/types.ts';

export const TABS = ['config', 'stats', 'instances', 'version', 'notes'] as const;
export type Tab = (typeof TABS)[number];

export const TAB_LABEL: Record<Tab, string> = {
	config: 'Config',
	stats: 'Stats',
	instances: 'Instances',
	version: 'Version',
	notes: 'Notes'
};

export interface View {
	id: string;
	/** The flow whose canvas is open; absent on the integration canvas. */
	flow?: string;
	/** On the integration canvas: the selected flow. */
	select?: string;
	/** On a flow canvas: the selected step. */
	step?: string;
	tab: Tab;
	/** The revision asked for; absent means the default. */
	rev?: Revision;
}

const REVISION = /^([1-9][0-9]*|draft)$/;

export function viewOf(params: { id?: string; flow?: string }, query: Pick<URLSearchParams, 'get'>): View {
	const view: View = { id: params.id ?? '', tab: 'config' };
	if (params.flow) view.flow = params.flow;
	const tab = query.get('tab');
	if (tab && (TABS as readonly string[]).includes(tab)) view.tab = tab as Tab;
	const rev = query.get('rev');
	if (rev && REVISION.test(rev)) view.rev = rev;
	if (view.flow) {
		const step = query.get('step');
		if (step) view.step = step;
	} else {
		const select = query.get('select');
		if (select) view.select = select;
	}
	return view;
}

/** The path and query of a view. */
export function hrefOf(view: View): string {
	const path = view.flow
		? `/i/${encodeURIComponent(view.id)}/f/${encodeURIComponent(view.flow)}`
		: `/i/${encodeURIComponent(view.id)}`;
	const query = new URLSearchParams();
	if (view.flow && view.step) query.set('step', view.step);
	if (!view.flow && view.select) query.set('select', view.select);
	if (view.tab !== 'config') query.set('tab', view.tab);
	if (view.rev) query.set('rev', view.rev);
	const search = query.toString();
	return search ? `${path}?${search}` : path;
}

/** What the sidebar is about: the integration, a flow or a step. */
export type Subject =
	| { kind: 'integration' }
	| { kind: 'flow'; flow: string }
	| { kind: 'step'; flow: string; step: string };

export function subjectOf(view: View): Subject {
	if (view.flow && view.step) return { kind: 'step', flow: view.flow, step: view.step };
	if (view.flow) return { kind: 'flow', flow: view.flow };
	if (view.select) return { kind: 'flow', flow: view.select };
	return { kind: 'integration' };
}
