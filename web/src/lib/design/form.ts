// The Config form of a step, generated from its catalog entry, and what a
// changed field sends: pure functions, tested without a browser.
//
// An option is almost always a scalar. A few steps write one as a list or an
// object (OptionValue of the contract): such a value is shown as JSON text
// and is read-only here; it is changed in the source.

import type { CatalogEntry, CatalogStep, Diagnostic, Edit, OptionSpec, Scalar, StepNode } from '../api/types.ts';

/** `json`: a list or an object, shown as JSON text, read-only. */
export type InputKind = 'select' | 'switch' | 'number' | 'text' | 'textarea' | 'json';

export interface Field {
	name: string;
	/** What the catalog says of the option; absent for an option it does not list. */
	spec?: OptionSpec;
	/** The value the step sets, when it is a scalar; absent when it sets none (the default applies). */
	value?: Scalar;
	/** A value the step sets that is a list, an object or null, as JSON text. Such a field is read-only. */
	json?: string;
	/**
	 * The value the step sets is not one its input can show: an enum value
	 * that is not a choice, or a word where the catalog says number. A number
	 * or a switch then falls back to a text field; a select gets the value as
	 * an extra choice. The diagnostic of the validation says what is wrong.
	 */
	foreign?: boolean;
	input: InputKind;
	required: boolean;
	/** The default, as a hint. */
	hint?: string;
	/** The diagnostics of the validation that name this option. */
	diagnostics: Diagnostic[];
}

export interface StepForm {
	/** Required options and those the step sets, in the order of the catalog. */
	primary: Field[];
	/** Every other option of the catalog: under "More options". */
	more: Field[];
	/** Options the step sets that the catalog does not list: a plain key and value. */
	unlisted: Field[];
}

/** The kind of the catalog entry whose options describe this step's options. */
export function catalogStepOf(entry: CatalogEntry | undefined, step: StepNode): CatalogStep | undefined {
	if (!entry || !step.catalogKind) return undefined;
	return entry.steps.find((candidate) => candidate.kind === step.catalogKind);
}

/** Whether an option value is a scalar, the kind of value a form edits. */
export function isScalar(value: unknown): value is Scalar {
	return typeof value === 'string' || typeof value === 'boolean' || (typeof value === 'number' && Number.isFinite(value));
}

const LONG_NAMES = /expression|script|query|template|body|xpath|jsonpath|sql/i;

/** Long values, such as expressions, get a field of several lines. */
function isLong(name: string, value: Scalar | undefined): boolean {
	return LONG_NAMES.test(name) || (typeof value === 'string' && (value.length > 40 || value.includes('\n')));
}

function inputOf(spec: OptionSpec | undefined, name: string, value: Scalar | undefined): InputKind {
	if (!spec) return isLong(name, value) ? 'textarea' : 'text';
	if (spec.enum && spec.enum.length > 0) return 'select';
	switch (spec.type) {
		case 'boolean':
			return 'switch';
		case 'integer':
		case 'number':
			return 'number';
		default:
			return isLong(name, value) ? 'textarea' : 'text';
	}
}

/** A value as it reads in a field; a list or an object as JSON text. */
export function display(value: unknown): string {
	if (value === undefined) return '';
	if (isScalar(value)) return typeof value === 'string' ? value : String(value);
	return JSON.stringify(value, null, 2);
}

/** Whether a scalar is a value of the kind the catalog says the option takes. */
function fits(spec: OptionSpec, value: Scalar): boolean {
	if (spec.enum && spec.enum.length > 0) return spec.enum.some((choice) => choice === value);
	switch (spec.type) {
		case 'integer':
			return Number.isInteger(value);
		case 'number':
			return typeof value === 'number';
		case 'boolean':
			return typeof value === 'boolean';
		default:
			return true;
	}
}

/** Sets the value of a field: a scalar as it is, anything else as read-only JSON text. */
function setValue(field: Field, value: unknown): void {
	if (value === undefined) return;
	if (isScalar(value)) {
		field.value = value;
		if (field.spec && !fits(field.spec, value)) {
			field.foreign = true;
			// A select can show it as an extra choice; a number field or a switch cannot.
			if (field.input === 'number' || field.input === 'switch') field.input = 'text';
		}
	} else {
		field.json = display(value);
		field.input = 'json';
	}
}

/** The fields of a step's form. Without a catalog step, every option it sets is a plain key and value. */
export function stepForm(
	step: StepNode,
	catalog: CatalogStep | undefined,
	diagnostics: readonly Diagnostic[] = []
): StepForm {
	const own = (name: string) =>
		diagnostics.filter((d) => d.flow !== undefined && d.step === step.id && d.option === name);
	const has = (name: string) => Object.prototype.hasOwnProperty.call(step.options, name);

	const primary: Field[] = [];
	const more: Field[] = [];
	const listed = new Set<string>();
	for (const spec of catalog?.options ?? []) {
		listed.add(spec.name);
		const value: unknown = has(spec.name) ? step.options[spec.name] : undefined;
		const field: Field = {
			name: spec.name,
			spec,
			input: inputOf(spec, spec.name, isScalar(value) ? value : undefined),
			required: spec.required === true,
			diagnostics: own(spec.name)
		};
		setValue(field, value);
		if (spec.default !== undefined) field.hint = display(spec.default);
		if (field.required || value !== undefined) primary.push(field);
		else more.push(field);
	}

	const unlisted = Object.keys(step.options)
		.filter((name) => !listed.has(name))
		.map((name): Field => {
			const value: unknown = step.options[name];
			const field: Field = {
				name,
				input: inputOf(undefined, name, isScalar(value) ? value : undefined),
				required: false,
				diagnostics: own(name)
			};
			setValue(field, value);
			return field;
		});

	return { primary, more, unlisted };
}

/** Why a list or an object is not changed through the form. */
export const READ_ONLY = 'A list or an object is changed in the source of the integration, not here.';

export type FieldChange = { edit: Edit } | { error: string } | { unchanged: true };

/**
 * The value an option has as far as a field knows: what it last sent, while
 * that is on its way, or else what the graph says. `{}` is "not set".
 */
export interface Current {
	value?: Scalar;
}

/** What an edit makes the option: its value, or not set. */
export function currentAfter(edit: Edit): Current {
	return edit.op === 'setOption' ? { value: edit.value } : {};
}

/**
 * What committing `raw` in a field sends for the step `step` of flow `flow`.
 * An empty field removes the option, so that its default applies; a value
 * equal to the current one sends nothing; a value the field cannot mean (a
 * word in a number field) is an error and sends nothing. The current value
 * is the one the field last sent while that is on its way (`current`), so
 * that a quick retype back to the earlier value is sent too.
 */
export function fieldChange(
	flow: string,
	step: string,
	field: Field,
	raw: string | boolean,
	current: Current = field.value === undefined ? {} : { value: field.value }
): FieldChange {
	const target = { flow, step, option: field.name };
	if (field.json !== undefined) return { error: READ_ONLY };

	if (typeof raw === 'boolean') {
		if (current.value === raw) return { unchanged: true };
		return { edit: { op: 'setOption', ...target, value: raw } };
	}

	if (raw.trim() === '') {
		if (current.value === undefined) return { unchanged: true };
		return { edit: { op: 'removeOption', ...target } };
	}

	// The value as it stands, also one the field cannot mean (a foreign value), is no change.
	if (current.value !== undefined && raw === display(current.value)) return { unchanged: true };
	const parsed = parse(field, raw);
	if ('error' in parsed) return parsed;
	if (parsed.value === current.value) return { unchanged: true };
	return { edit: { op: 'setOption', ...target, value: parsed.value } };
}

/** "Reset to default": the option goes, and its default applies. */
export function resetChange(
	flow: string,
	step: string,
	field: Field,
	current: Current = field.value === undefined ? {} : { value: field.value }
): FieldChange {
	if (field.json !== undefined) return { error: READ_ONLY };
	if (current.value === undefined) return { unchanged: true };
	return { edit: { op: 'removeOption', flow, step, option: field.name } };
}

function parse(field: Field, raw: string): { value: Scalar } | { error: string } {
	const spec = field.spec;

	if (spec?.enum && spec.enum.length > 0) {
		const match = spec.enum.find((choice) => display(choice) === raw);
		if (match === undefined) return { error: `Choose one of ${spec.enum.map(display).join(', ')}.` };
		return { value: match };
	}

	if (!spec) {
		// A plain key and value: keep the kind of value the step has.
		const text = raw.trim();
		if (typeof field.value === 'number' && isNumber(text)) return { value: Number(text) };
		if (typeof field.value === 'boolean' && (text === 'true' || text === 'false')) return { value: text === 'true' };
		return { value: raw };
	}

	switch (spec.type) {
		case 'integer':
		case 'number': {
			const text = raw.trim();
			if (!isNumber(text)) return { error: spec.type === 'integer' ? 'A whole number.' : 'A number.' };
			const value = Number(text);
			if (spec.type === 'integer' && !Number.isInteger(value)) return { error: 'A whole number.' };
			if (spec.minimum !== undefined && value < spec.minimum) return { error: `At least ${spec.minimum}.` };
			return { value };
		}
		case 'boolean': {
			const text = raw.trim();
			if (text !== 'true' && text !== 'false') return { error: 'true or false.' };
			return { value: text === 'true' };
		}
		default:
			return { value: raw };
	}
}

function isNumber(text: string): boolean {
	return /^[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$/.test(text);
}
