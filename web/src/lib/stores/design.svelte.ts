// DesignState ties together what the design view of one integration shows:
// the view from the URL (canvas, selection, tab, revision), the stores of
// the integration, and what follows from them (which revision is shown,
// whether it is editable, its graph, diagnostics and change marks). It owns
// no data of its own: the URL owns the view, the stores own the rest.

import type { Edit, StepNode, FlowNode, VersionDetail } from '../api/types.ts';
import { contentOf, shownOf, type Shown, type ShownContent } from '../design/shown.ts';
import { hrefOf, subjectOf, type Subject, type View } from '../design/view.ts';
import type { DraftStore } from './draft.svelte.ts';
import type { IntegrationStore } from './integration.svelte.ts';
import type { NotesStore } from './notes.svelte.ts';

export interface Navigate {
	(href: string, options?: { replace?: boolean }): void;
}

export interface DesignStateOptions {
	integration: IntegrationStore;
	draft: DraftStore;
	notes: NotesStore;
	/** The view the URL says. */
	view: () => View;
	/** Goes to another URL of the app. */
	navigate: Navigate;
}

export class DesignState {
	readonly integration: IntegrationStore;
	readonly draft: DraftStore;
	readonly notes: NotesStore;
	readonly #view: () => View;
	readonly #navigate: Navigate;

	readonly view: View = $derived.by(() => this.#view());
	readonly subject: Subject = $derived.by(() => subjectOf(this.view));
	readonly shown: Shown = $derived.by(() =>
		shownOf({ asked: this.view.rev, draft: this.draft.draft, latest: this.integration.latest })
	);
	// Nothing is shown before the store knows whether there is a draft: the
	// canvas would show the latest version and then jump to the draft.
	readonly content: ShownContent = $derived.by(() =>
		this.draft.loaded || this.draft.problem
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
		this.#view = options.view;
		this.#navigate = options.navigate;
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
		const applied = await this.draft.edit(edits, this.shown.baseVersion);
		// A version was asked for by number; the draft made from it is what to show now.
		if (applied && this.view.rev && this.view.rev !== 'draft') this.go({ rev: undefined }, { replace: true });
		return applied;
	}

	/** Replaces the source, making a draft from the version shown when there is none. */
	async putSource(source: string): Promise<boolean> {
		const base = this.shown.revision === 'draft' ? undefined : this.shown.revision;
		const applied = await this.draft.putSource(source, base);
		if (applied && this.view.rev && this.view.rev !== 'draft') this.go({ rev: undefined }, { replace: true });
		return applied;
	}
}
