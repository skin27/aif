import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';
import type { CatalogEntry, Diagnostic, StepNode } from '../api/types.ts';
import { catalogStepOf, currentAfter, display, fieldChange, resetChange, stepForm, type Field } from './form.ts';

const CATALOG = JSON.parse(
	readFileSync(new URL('../../../../api/fixtures/factory-catalog-orders.json', import.meta.url), 'utf8')
) as Record<string, CatalogEntry>;

const tick: StepNode = {
	id: 'tick',
	kind: 'source',
	function: 'timer',
	catalogKind: 'source',
	uri: 'timer:orders',
	options: { period: 1000 },
	links: []
};

const done: StepNode = {
	id: 'done',
	kind: 'sink',
	function: 'log',
	catalogKind: 'action',
	uri: 'log',
	options: { showBody: true, level: 'loud' },
	links: []
};

const retry: StepNode = {
	id: 'retry',
	kind: 'error',
	function: 'failedexchange',
	uri: 'failedexchange',
	options: { maximumRedeliveries: 2, redeliveryDelay: 200 },
	links: []
};

function field(form: ReturnType<typeof stepForm>, name: string): Field {
	const found = [...form.primary, ...form.more, ...form.unlisted].find((candidate) => candidate.name === name);
	if (!found) throw new Error(`no field ${name}`);
	return found;
}

describe('the form of a step', () => {
	it('finds the catalog step of the kind the step has in the catalog', () => {
		expect(catalogStepOf(CATALOG.timer, tick)?.kind).toBe('source');
		// A queue sink is described by the action of queue.
		expect(catalogStepOf(CATALOG.log, done)?.kind).toBe('action');
		expect(catalogStepOf(CATALOG.log, retry)).toBeUndefined();
		expect(catalogStepOf(undefined, tick)).toBeUndefined();
	});

	it('puts required options and those the step sets first, the others under More options', () => {
		const form = stepForm(tick, catalogStepOf(CATALOG.timer, tick));

		expect(form.primary.map((f) => f.name)).toEqual(['period']);
		expect(form.more.map((f) => f.name)).toEqual(['path', 'repeatCount']);
		expect(form.unlisted).toEqual([]);

		const setheader: StepNode = { ...tick, id: 'h', function: 'setheader', catalogKind: 'action', options: { value: 'x' } };
		const header = stepForm(setheader, catalogStepOf(CATALOG.setheader, setheader));
		// name is required and not set: first, in the order of the catalog.
		expect(header.primary.map((f) => [f.name, f.required])).toEqual([
			['name', true],
			['value', false]
		]);
	});

	it('chooses the input by type and shows the default as a hint', () => {
		const form = stepForm(tick, catalogStepOf(CATALOG.timer, tick));
		expect(field(form, 'period')).toMatchObject({ input: 'number', value: 1000, hint: '1000' });
		expect(field(form, 'path')).toMatchObject({ input: 'text' });

		const log = stepForm(done, catalogStepOf(CATALOG.log, done));
		expect(field(log, 'showBody')).toMatchObject({ input: 'switch', value: true });
		expect(field(log, 'showHeaders')).toMatchObject({ input: 'switch', hint: 'false' });

		const setbody: StepNode = { ...tick, id: 'b', function: 'setbody', catalogKind: 'action', options: {} };
		const body = stepForm(setbody, catalogStepOf(CATALOG.setbody, setbody));
		expect(field(body, 'language')).toMatchObject({ input: 'select' });
		expect(field(body, 'expression')).toMatchObject({ input: 'textarea' });
	});

	it('shows an option the catalog does not list as a plain key and value, with its diagnostics', () => {
		const diagnostics: Diagnostic[] = [
			{ severity: 'error', code: 'unknown-option', message: 'log: unknown option level', flow: 'fulfil', step: 'done', option: 'level' },
			{ severity: 'error', code: 'unknown-option', message: 'other step', flow: 'fulfil', step: 'next', option: 'level' }
		];
		const form = stepForm(done, catalogStepOf(CATALOG.log, done), diagnostics);

		expect(form.unlisted.map((f) => [f.name, f.input, f.value])).toEqual([['level', 'text', 'loud']]);
		expect(field(form, 'level').diagnostics.map((d) => d.message)).toEqual(['log: unknown option level']);
		expect(field(form, 'showBody').diagnostics).toEqual([]);
	});

	it('shows a list or an object as JSON text, read-only, and keeps scalars editable', () => {
		const currencies = {
			...tick,
			id: 'currencies',
			function: 'setheader',
			catalogKind: 'action',
			options: { name: 'currencies', value: ['EUR', 'USD'], extra: { a: 1 }, none: null }
		} as unknown as StepNode;
		const form = stepForm(currencies, catalogStepOf(CATALOG.setheader, currencies));

		const value = field(form, 'value');
		expect(value).toMatchObject({ input: 'json', json: '[\n  "EUR",\n  "USD"\n]' });
		expect(value.value).toBeUndefined();
		// Set, so it comes first.
		expect(form.primary.map((f) => f.name)).toContain('value');
		expect(field(form, 'extra')).toMatchObject({ input: 'json', json: '{\n  "a": 1\n}' });
		expect(field(form, 'none')).toMatchObject({ input: 'json', json: 'null' });
		expect(field(form, 'name')).toMatchObject({ input: 'text', value: 'currencies' });

		// The form sends nothing for it, not even a reset.
		expect(fieldChange('main', 'currencies', value, 'x')).toEqual({ error: expect.stringContaining('source') });
		expect(resetChange('main', 'currencies', value)).toEqual({ error: expect.stringContaining('source') });
		expect(fieldChange('main', 'currencies', field(form, 'name'), 'rates')).toMatchObject({ edit: { value: 'rates' } });
		expect(display(['a'])).toBe('[\n  "a"\n]');
	});

	it('shows a value its input cannot show as it is written: a word in a number field, an enum value that is no choice', () => {
		const odd = { ...tick, options: { period: '5s', repeatCount: 2.5 } } as StepNode;
		const form = stepForm(odd, catalogStepOf(CATALOG.timer, odd));
		expect(field(form, 'period')).toMatchObject({ input: 'text', value: '5s', foreign: true });
		expect(field(form, 'repeatCount')).toMatchObject({ input: 'text', value: 2.5, foreign: true });

		const setbody: StepNode = { ...tick, id: 'b', function: 'setbody', catalogKind: 'action', options: { language: 'groovy' } };
		const language = field(stepForm(setbody, catalogStepOf(CATALOG.setbody, setbody)), 'language');
		// A select keeps it as an extra choice.
		expect(language).toMatchObject({ input: 'select', value: 'groovy', foreign: true });

		const log: StepNode = { ...done, options: { showBody: 'yes' } };
		expect(field(stepForm(log, catalogStepOf(CATALOG.log, log)), 'showBody')).toMatchObject({ input: 'text', value: 'yes', foreign: true });

		// A fitting value is not foreign.
		expect(field(stepForm(tick, catalogStepOf(CATALOG.timer, tick)), 'period').foreign).toBeUndefined();

		// Leaving it as written sends nothing; a number in its place is sent as a number.
		expect(fieldChange('intake', 'tick', field(form, 'period'), '5s')).toEqual({ unchanged: true });
		expect(fieldChange('intake', 'tick', field(form, 'period'), '5000')).toMatchObject({ edit: { value: 5000 } });
	});

	it('shows every option of a step without a catalog entry as a plain key and value', () => {
		const form = stepForm(retry, undefined);

		expect(form.primary).toEqual([]);
		expect(form.more).toEqual([]);
		expect(form.unlisted.map((f) => [f.name, f.value])).toEqual([
			['maximumRedeliveries', 2],
			['redeliveryDelay', 200]
		]);
	});
});

describe('what a committed field sends', () => {
	const timer = stepForm(tick, catalogStepOf(CATALOG.timer, tick));
	const period = field(timer, 'period');
	const repeat = field(timer, 'repeatCount');

	it('a number as a number', () => {
		expect(fieldChange('intake', 'tick', period, '2500')).toEqual({
			edit: { op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value: 2500 }
		});
		expect(fieldChange('intake', 'tick', period, ' 2500 ')).toMatchObject({ edit: { value: 2500 } });
	});

	it('the same value as nothing', () => {
		expect(fieldChange('intake', 'tick', period, '1000')).toEqual({ unchanged: true });
	});

	it('compares with the value last sent while that is on its way: a quick retype back is sent', () => {
		// 2000 was sent and its answer has not arrived: the graph still says 1000.
		const sent = currentAfter({ op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value: 2000 });
		expect(fieldChange('intake', 'tick', period, '1000', sent)).toEqual({
			edit: { op: 'setOption', flow: 'intake', step: 'tick', option: 'period', value: 1000 }
		});
		expect(fieldChange('intake', 'tick', period, '2000', sent)).toEqual({ unchanged: true });

		// A removal was sent: the field is not set as far as it knows.
		const removed = currentAfter({ op: 'removeOption', flow: 'intake', step: 'tick', option: 'period' });
		expect(removed).toEqual({});
		expect(fieldChange('intake', 'tick', period, '', removed)).toEqual({ unchanged: true });
		expect(fieldChange('intake', 'tick', period, '1000', removed)).toMatchObject({ edit: { value: 1000 } });
		expect(resetChange('intake', 'tick', period, removed)).toEqual({ unchanged: true });
	});

	it('an empty field as removeOption, so that the default applies; nothing when it was not set', () => {
		expect(fieldChange('intake', 'tick', period, '')).toEqual({
			edit: { op: 'removeOption', flow: 'intake', step: 'tick', option: 'period' }
		});
		expect(fieldChange('intake', 'tick', period, '   ')).toMatchObject({ edit: { op: 'removeOption' } });
		expect(fieldChange('intake', 'tick', repeat, '')).toEqual({ unchanged: true });
	});

	it('refuses what an integer field cannot mean, and a value below the minimum', () => {
		expect(fieldChange('intake', 'tick', period, '1.5')).toEqual({ error: 'A whole number.' });
		expect(fieldChange('intake', 'tick', period, 'soon')).toEqual({ error: 'A whole number.' });
		expect(fieldChange('intake', 'tick', period, '0')).toEqual({ error: 'At least 1.' });
		// repeatCount has no minimum.
		expect(fieldChange('intake', 'tick', repeat, '-1')).toMatchObject({ edit: { value: -1 } });
	});

	it('a boolean as a boolean', () => {
		const log = stepForm(done, catalogStepOf(CATALOG.log, done));
		expect(fieldChange('fulfil', 'done', field(log, 'showBody'), false)).toEqual({
			edit: { op: 'setOption', flow: 'fulfil', step: 'done', option: 'showBody', value: false }
		});
		expect(fieldChange('fulfil', 'done', field(log, 'showBody'), true)).toEqual({ unchanged: true });
		expect(fieldChange('fulfil', 'done', field(log, 'showHeaders'), true)).toMatchObject({ edit: { value: true } });
	});

	it('an enum as the value of the catalog, and only one of them', () => {
		const setbody: StepNode = { ...tick, id: 'b', function: 'setbody', catalogKind: 'action', options: {} };
		const language = field(stepForm(setbody, catalogStepOf(CATALOG.setbody, setbody)), 'language');

		expect(fieldChange('f', 'b', language, 'simple')).toMatchObject({ edit: { value: 'simple' } });
		expect(fieldChange('f', 'b', language, 'groovy')).toEqual({ error: 'Choose one of constant, simple.' });
	});

	it('a string as it is, spaces included', () => {
		const setbody: StepNode = { ...tick, id: 'b', function: 'setbody', catalogKind: 'action', options: {} };
		const expression = field(stepForm(setbody, catalogStepOf(CATALOG.setbody, setbody)), 'expression');

		expect(fieldChange('f', 'b', expression, ' ${body} ')).toMatchObject({ edit: { value: ' ${body} ' } });
	});

	it('a plain key and value keeps the kind of value the step has', () => {
		const form = stepForm(retry, undefined);
		const redeliveries = field(form, 'maximumRedeliveries');

		expect(fieldChange('intake', 'retry', redeliveries, '3')).toMatchObject({ edit: { value: 3 } });
		expect(fieldChange('intake', 'retry', redeliveries, 'three')).toMatchObject({ edit: { value: 'three' } });
		const level = field(stepForm(done, undefined), 'level');
		expect(fieldChange('fulfil', 'done', level, '42')).toMatchObject({ edit: { value: '42' } });
	});

	it('reset to default removes the option, and does nothing when it is not set', () => {
		expect(resetChange('intake', 'tick', period)).toEqual({
			edit: { op: 'removeOption', flow: 'intake', step: 'tick', option: 'period' }
		});
		expect(resetChange('intake', 'tick', repeat)).toEqual({ unchanged: true });
	});

	it('displays values as text', () => {
		expect(display(undefined)).toBe('');
		expect(display(false)).toBe('false');
		expect(display(1.5)).toBe('1.5');
	});
});
