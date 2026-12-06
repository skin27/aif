// NotesStore owns the notes of one integration: of the integration itself,
// its flows and its steps. Notes belong to the integration, not to a version.

import { ApiError, type Api } from '../api/client.ts';
import type { Note, Problem, Target } from '../api/types.ts';

type NotesApi = Pick<Api, 'listNotes' | 'putNote' | 'deleteNote'>;

function problemOf(error: unknown): Problem {
	return error instanceof ApiError ? error.problem : { title: 'The request failed', status: 0, detail: String(error) };
}

/** The key of a target: `""`, `flow` or `flow/step`. */
export function targetKey(target: Target): string {
	if (!target.flow) return '';
	return target.step ? `${target.flow}/${target.step}` : target.flow;
}

export class NotesStore {
	readonly id: string;
	notes = $state.raw<Note[]>([]);
	loaded = $state(false);
	problem = $state.raw<Problem>();
	/** The key of the target a save or delete is running for. */
	saving = $state<string>();

	readonly #api: NotesApi;

	constructor(id: string, api: NotesApi) {
		this.id = id;
		this.#api = api;
	}

	/** The note of a target, if it has one. */
	of(target: Target): Note | undefined {
		const key = targetKey(target);
		return this.notes.find((note) => targetKey(note.target) === key);
	}

	async load(): Promise<void> {
		try {
			this.notes = (await this.#api.listNotes(this.id)).notes;
			this.loaded = true;
			this.problem = undefined;
		} catch (error) {
			this.problem = problemOf(error);
		}
	}

	/** Sets the note of a target. Answers the problem when it did not work. */
	async put(target: Target, markdown: string): Promise<Problem | undefined> {
		const key = targetKey(target);
		this.saving = key;
		try {
			const note = await this.#api.putNote(this.id, { target: clean(target), markdown });
			this.notes = [...this.notes.filter((other) => targetKey(other.target) !== key), note];
			return undefined;
		} catch (error) {
			return problemOf(error);
		} finally {
			this.saving = undefined;
		}
	}

	/** Deletes the note of a target. */
	async delete(target: Target): Promise<Problem | undefined> {
		const key = targetKey(target);
		this.saving = key;
		try {
			await this.#api.deleteNote(this.id, clean(target));
			this.notes = this.notes.filter((other) => targetKey(other.target) !== key);
			return undefined;
		} catch (error) {
			return problemOf(error);
		} finally {
			this.saving = undefined;
		}
	}
}

/** Only the fields a target has. */
function clean(target: Target): Target {
	const out: Target = {};
	if (target.flow) out.flow = target.flow;
	if (target.flow && target.step) out.step = target.step;
	return out;
}
