// DesignState ties together what the design view of one integration shows:
// the view from the URL (canvas, selection, tab, revision), the stores of
// the integration, and what follows from them (which revision is shown,
// whether it is editable, its graph, diagnostics and change marks). The URL
// owns the view and the stores own the data; what it holds itself is the
// text of the source editor that is not applied yet, so that it survives a
// change of selection or tab.
//
// A navigation that follows an answer (after Save, Discard or an edit)
// happens only while the user is still where they started it: an
// integration that was left, or another canvas, means they went elsewhere.
// A change of selection or tab meanwhile is not elsewhere: such a navigation
// only changes the revision of the view as it is then.
//
// In Trace mode nothing is editable, and the canvas shows a version, never
// the draft: the one the selected execution ran when it is known, else the
// deployed one (or the one the URL asks for).

import type { Edit, StepNode, FlowNode, VersionDetail } from '../api/types.ts';
import { contentOf, shownOf, type Shown, type ShownContent } from '../design/shown.ts';
import { hrefOf, subjectOf, type Subject, type View } from '../design/view.ts';
import type { DraftStore } from './draft.svelte.ts';
import type { IntegrationStore } from './integration.svelte.ts';
import type { NotesStore } from './notes.svelte.ts';
import type { TraceStore } from './trace.svelte.ts';

export interface Navigate {
	(href: string, options?: { replace?: boolean }): void;
}

export interface DesignStateOptions {
	integration: IntegrationStore;
	draft: DraftStore;
	notes: NotesStore;
	/** Trace mode's store of the integration. */
	trace?: TraceStore;
	/** The view the URL says. */
	view: () => View;
	/** Goes to another URL of the app. */
	navigate: Navigate;
	/** Where the page is now: its path (the canvas). */
	where: () => string;
	/**
	 * Why the roles of the page do not allow changing the integration (edits,
	 * save, discard, deploy, notes); `undefined` when they do.
	 */
	denied?: () => string | undefined;
}

/** Text of the source editor that is not applied yet, and what it was made from. */
export interface SourceEdit {
	/** The revision whose source it was taken from. */
	revision: 'draft' | number;
	/** The source it was taken from. */
	base: string;
	text: string;
}

export class DesignState {
	readonly integration: IntegrationStore;
	readonly draft: DraftStore;
	readonly notes: NotesStore;
	readonly trace?: TraceStore;
	readonly #view: () => View;
	readonly #navigate: Navigate;
	readonly #where: () => string;
	readonly #denied: () => string | undefined;
	#closed = false;

	/** The text of the source editor; `undefined` while it follows the source shown. */
	sourceEdit = $state.raw<SourceEdit>();

	readonly view: View = $derived.by(() => this.#view());
	readonly subject: Subject = $derived.by(() => subjectOf(this.view));
	readonly shown: Shown = $derived.by(() => {
		if (this.view.mode === 'trace') {
			const asked = this.view.rev && this.view.rev !== 'draft' ? Number(this.view.rev) : undefined;
			const ran = this.trace?.selectedSummary?.version;
			return { revision: asked ?? ran ?? this.integration.deployed, editable: false };
		}
		const shown = shownOf({ asked: this.view.rev, draft: this.draft.draft, latest: this.integration.latest });
		// What the roles do not allow is shown read-only, as an older version is.
		return this.denied && shown.editable ? { revision: shown.revision, editable: false } : shown;
	});
	// Nothing is shown before the store knows whether there is a draft: the
	// canvas would show the latest version and then jump to the draft, or,
	// when the read failed, show a version as if there were no draft.
	readonly content: ShownContent = $derived.by(() =>
		this.draft.loaded
			? contentOf(this.shown, this.draft.draft, (number) => this.integration.version(number))
			: { diagnostics: [] }
	);
	/** The version shown whole, when a version (not the draft) is shown. */
	readonly version: VersionDetail | undefined = $derived.by(() =>
		typeof this.shown.revision === 'number' ? this.integration.version(this.shown.revision) : undefined
	);

	constructor(options: DesignStateOptions) {
		this.integration = options.integration;
		this.draft = options.draft;
		this.notes = options.notes;
		this.trace = options.trace;
		this.#view = options.view;
		this.#navigate = options.navigate;
		this.#where = options.where;
		this.#denied = options.denied ?? (() => undefined);
	}

	/** Whether the view is in Trace mode: read-only, with the execution list. */
	get tracing(): boolean {
		return this.view.mode === 'trace';
	}

	/** Why the roles of the page do not allow changing the integration; `undefined` when they do. */
	get denied(): string | undefined {
		return this.#denied();
	}

	/** Whether the source editor holds text that differs from what it was taken from. */
	get sourceDirty(): boolean {
		return this.sourceEdit !== undefined && this.sourceEdit.text !== this.sourceEdit.base;
	}

	/** Keeps the text of the source editor, taken from the source of `revision`. */
	editSource(revision: 'draft' | number, base: string, text: string): void {
		this.sourceEdit = { revision, base, text };
	}

	/** Lets the text of the source editor go: it follows the source shown again. */
	discardSourceEdit(): void {
		this.sourceEdit = undefined;
	}

	/**
	 * A check for later: answers whether the user is still where they were
	 * when it was made (the same integration, the same canvas).
	 */
	here(): () => boolean {
		const start = this.#where();
		return () => !this.#closed && this.#where() === start;
	}

	/** Whether the integration is still open. */
	get alive(): boolean {
		return !this.#closed;
	}

	/** The integration is left: no navigation of an answer that arrives later. */
	close(): void {
		this.#closed = true;
	}

	/** The source of what is shown: the draft's, or the version's. */
	get source(): string | undefined {
		if (this.shown.revision === 'draft') return this.draft.draft?.source;
		return this.version?.source;
	}

	/** A flow of the graph shown. */
	flow(id: string | undefined): FlowNode | undefined {
		if (id === undefined) return undefined;
		return this.content.graph?.flows.find((flow) => flow.id === id);
	}

	/** A step of a flow of the graph shown. */
	step(flow: string | undefined, step: string | undefined): StepNode | undefined {
		if (step === undefined) return undefined;
		return this.flow(flow)?.steps.find((candidate) => candidate.id === step);
	}

	/** The URL of the view changed by `change`. */
	href(change: Partial<View>): string {
		return hrefOf({ ...this.view, ...change });
	}

	/** Goes to the view changed by `change`: a new history entry, or in place with `replace`. */
	go(change: Partial<View>, options: { replace?: boolean } = {}): void {
		if (this.#closed) return;
		const next = this.href(change);
		this.#navigate(next, options);
	}

	/** Selects a flow (integration canvas) or a step (flow canvas), or nothing. */
	select(id: string | undefined): void {
		if (this.view.flow) {
			if (this.view.step === id) return;
			this.go({ step: id }, { replace: true });
		} else {
			if (this.view.select === id) return;
			this.go({ select: id }, { replace: true });
		}
	}

	/** Opens the canvas of a flow, with nothing selected in it. */
	openFlow(flow: string): void {
		this.go({ flow, step: undefined, select: undefined });
	}

	/** Back to the integration canvas, with the flow that was open selected. */
	openIntegration(): void {
		this.go({ flow: undefined, step: undefined, select: this.view.flow });
	}

	/**
	 * Applies edits to the draft, making one from the version shown when there
	 * is none. Answers whether they were applied.
	 */
	async edit(edits: Edit[]): Promise<boolean> {
		if (!this.shown.editable) return false;
		const stillHere = this.here();
		const applied = await this.draft.edit(edits, this.shown.baseVersion);
		// A version was asked for by number; the draft made from it is what to show now.
		if (applied && stillHere() && this.view.rev && this.view.rev !== 'draft') this.go({ rev: undefined }, { replace: true });
		return applied;
	}

	/** Replaces the source, making a draft from the version shown when there is none. */
	async putSource(source: string): Promise<boolean> {
		const base = this.shown.revision === 'draft' ? undefined : this.shown.revision;
		const stillHere = this.here();
		const applied = await this.draft.putSource(source, base);
		if (applied && stillHere() && this.view.rev && this.view.rev !== 'draft') this.go({ rev: undefined }, { replace: true });
		return applied;
	}
}
