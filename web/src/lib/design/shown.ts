// What the canvas shows: the draft when there is one, else a version
// (default the latest). A version that is not the latest is read-only, and
// so is any version while there is a draft: there is one place to edit.

import type { Changes, Diagnostic, Draft, Graph, Revision } from '../api/types.ts';

export interface Shown {
	/** `draft`, or the number of the version shown. */
	revision: 'draft' | number | undefined;
	/** Whether edits are allowed: on the draft, or on the latest version when there is no draft. */
	editable: boolean;
	/** The version an edit starts a draft from, when there is no draft yet. */
	baseVersion?: number;
}

export interface ShownInput {
	/** The revision the URL asks for. */
	asked?: Revision;
	draft?: Draft;
	/** The number of the newest version; undefined before it is known. */
	latest?: number;
}

export function shownOf({ asked, draft, latest }: ShownInput): Shown {
	const number = asked && asked !== 'draft' ? Number(asked) : undefined;
	if (draft && number === undefined) {
		// A draft that does not parse has no structure to edit through the canvas.
		return { revision: 'draft', editable: draft.graph !== undefined };
	}
	const revision = number ?? latest;
	if (revision === undefined) return { revision: undefined, editable: false };
	const editable = !draft && revision === latest;
	return editable ? { revision, editable, baseVersion: revision } : { revision, editable };
}

export interface ShownContent {
	graph?: Graph;
	diagnostics: Diagnostic[];
	changes?: Changes;
}

/** The graph, diagnostics and change marks of what is shown. */
export function contentOf(
	shown: Shown,
	draft: Draft | undefined,
	version: (number: number) => { graph: Graph } | undefined
): ShownContent {
	if (shown.revision === 'draft' && draft) {
		const content: ShownContent = { diagnostics: draft.validation.diagnostics };
		// A draft that does not parse: the canvas shows the version it is based on.
		const graph = draft.graph ?? version(draft.baseVersion)?.graph;
		if (graph) content.graph = graph;
		if (draft.changes) content.changes = draft.changes;
		return content;
	}
	if (typeof shown.revision === 'number') {
		const graph = version(shown.revision)?.graph;
		return graph ? { graph, diagnostics: [] } : { diagnostics: [] };
	}
	return { diagnostics: [] };
}

/** How many structural changes a draft has, for the draft bar. */
export function changeCount(changes: Changes | undefined): number {
	if (!changes) return 0;
	return (
		changes.flowsAdded.length +
		changes.flowsRemoved.length +
		changes.steps.filter((step) => !changes.flowsAdded.includes(step.flow) && !changes.flowsRemoved.includes(step.flow))
			.length +
		// A changed flow whose steps did not change (its name or options did) is a change of its own.
		changes.flowsChanged.filter((flow) => !changes.steps.some((step) => step.flow === flow)).length
	);
}
