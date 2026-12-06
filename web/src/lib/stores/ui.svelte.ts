// UiStore owns the tile filter: free text over name and id, and a set of
// states. It is the single way to filter. The search box and the state chips
// write to it, and so will the agent's UI directives in slice 3. The filter is
// mirrored in the URL query (`?q=order&state=failed,degraded`), so that a link
// reproduces the view.
//
// In the design view the selection is the URL itself (see design/view.ts).
// What the URL does not hold is a request to move the focus: a diagnostic
// that was clicked asks for the field of its option, or for its place in the
// source. The field that can take it does, and clears the request.

import type { IntegrationState, IntegrationSummary } from '../api/types.ts';

/** Every state, in the order the filter shows them: what needs attention first. */
export const STATES = [
	'failed',
	'degraded',
	'starting',
	'stopping',
	'running',
	'stopped'
] as const satisfies readonly IntegrationState[];

const QUERY_PARAM = 'q';
const STATE_PARAM = 'state';

/** Where the filter is mirrored. The app gives the address bar; a test gives a fake. */
export interface UrlMirror {
	/** The query of the current URL. */
	read(): URLSearchParams;
	/** Replaces the query of the current URL; it must not add a history entry. */
	write(query: URLSearchParams): void;
}

function isState(value: string): value is IntegrationState {
	return (STATES as readonly string[]).includes(value);
}

/** In the order of STATES, each at most once. */
function canonical(states: Iterable<IntegrationState>): IntegrationState[] {
	const wanted = new Set(states);
	return STATES.filter((state) => wanted.has(state));
}

/** Where the focus should go: the field of an option of a step, or a place in the source. */
export interface FocusRequest {
	flow?: string;
	step?: string;
	option?: string;
	line?: number;
	col?: number;
}

export class UiStore {
	/** A focus that is asked for and not taken yet. */
	focus = $state.raw<FocusRequest>();
	/**
	 * The page holds work that leaving it would ask about (text in the source
	 * editor that is not applied). The assistant moves no one then.
	 */
	unsavedWork = $state(false);
	#query = $state('');
	#states = $state.raw<readonly IntegrationState[]>([]);
	readonly #mirror?: UrlMirror;

	/** The words of the query, lower case. */
	readonly #terms = $derived(this.#query.toLowerCase().split(/\s+/).filter(Boolean));

	constructor(mirror?: UrlMirror) {
		this.#mirror = mirror;
		this.syncFromUrl();
	}

	/** The free text. Every word of it must occur in the name or the id of a tile. */
	get query(): string {
		return this.#query;
	}

	set query(text: string) {
		if (text === this.#query) return;
		this.#query = text;
		this.#writeUrl();
	}

	/** The states a tile may have; empty means every state. */
	get states(): readonly IntegrationState[] {
		return this.#states;
	}

	set states(states: readonly IntegrationState[]) {
		const next = canonical(states);
		if (next.join() === this.#states.join()) return;
		this.#states = next;
		this.#writeUrl();
	}

	/** Whether anything is filtered at all. */
	get active(): boolean {
		return this.#terms.length > 0 || this.#states.length > 0;
	}

	hasState(state: IntegrationState): boolean {
		return this.#states.includes(state);
	}

	toggleState(state: IntegrationState): void {
		this.states = this.hasState(state)
			? this.#states.filter((other) => other !== state)
			: [...this.#states, state];
	}

	/** Shows every tile again. */
	clear(): void {
		this.#query = '';
		this.#states = [];
		this.#writeUrl();
	}

	matches(summary: IntegrationSummary): boolean {
		if (this.#states.length > 0 && !this.#states.includes(summary.state)) return false;
		if (this.#terms.length === 0) return true;
		const name = summary.name.toLowerCase();
		const id = summary.id.toLowerCase();
		return this.#terms.every((term) => name.includes(term) || id.includes(term));
	}

	/** The tiles to show, in the order given. */
	filter(integrations: readonly IntegrationSummary[]): IntegrationSummary[] {
		return integrations.filter((summary) => this.matches(summary));
	}

	/**
	 * Takes the filter from the URL: at the start, and when the user moves
	 * through the history or follows a link. Values the URL cannot mean are
	 * ignored.
	 */
	syncFromUrl(): void {
		if (!this.#mirror) return;
		const params = this.#mirror.read();
		const query = params.get(QUERY_PARAM) ?? '';
		// The URL holds the trimmed text: do not take a space away under the cursor.
		if (query !== this.#query.trim()) this.#query = query;
		const states = canonical(
			(params.get(STATE_PARAM) ?? '')
				.split(',')
				.map((value) => value.trim())
				.filter(isState)
		);
		if (states.join() !== this.#states.join()) this.#states = states;
	}

	#writeUrl(): void {
		if (!this.#mirror) return;
		// Parameters this store does not own stay as they are.
		const params = new URLSearchParams(this.#mirror.read());
		const query = this.#query.trim();
		if (query) params.set(QUERY_PARAM, query);
		else params.delete(QUERY_PARAM);
		if (this.#states.length > 0) params.set(STATE_PARAM, this.#states.join(','));
		else params.delete(STATE_PARAM);
		this.#mirror.write(params);
	}
}
