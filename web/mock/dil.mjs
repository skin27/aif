// What the mock Factory knows of DIL: just enough to stand in for the
// workbench. It never parses DIL in general. It reads the option lists of
// the steps of a known graph out of a text (`… uri(key: value, …) as id`),
// rewrites one step's line when an option changes, checks options against
// the catalog, compares two graphs and diffs two texts line by line.
// Node only, no dependencies.

/** @typedef {{ key: string, value: string|number|boolean, offset: number }} Option */

const QUOTES = new Set(['"', "'", '`']);

function escapeRegExp(text) {
	return text.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
}

/**
 * The options of an option list (the text between the parentheses), each
 * with the offset of its key in that text. Throws on what it cannot read.
 * @returns {Option[]}
 */
export function parseOptions(inner) {
	const options = [];
	let i = 0;
	const skip = () => {
		while (i < inner.length && /\s/.test(inner[i])) i++;
	};
	while (true) {
		skip();
		if (i >= inner.length) break;
		const keyMatch = /^[A-Za-z_][A-Za-z0-9_.-]*/.exec(inner.slice(i));
		if (!keyMatch) throw new Error(`an option name was expected at ${i + 1}`);
		const key = keyMatch[0];
		const offset = i;
		i += key.length;
		skip();
		if (inner[i] !== ':') throw new Error(`":" was expected after ${key}`);
		i++;
		skip();
		let value;
		const c = inner[i];
		if (c === '[' || c === '{') {
			// A list or an object, written as JSON.
			const end = matchingBracket(inner, i);
			if (end < 0) throw new Error(`a list or an object of ${key} is not closed`);
			try {
				value = JSON.parse(inner.slice(i, end + 1));
			} catch {
				throw new Error(`the value of ${key} cannot be read`);
			}
			i = end + 1;
		} else if (QUOTES.has(c)) {
			let j = i + 1;
			let text = '';
			while (j < inner.length && inner[j] !== c) {
				if (inner[j] === '\\' && c === '"' && j + 1 < inner.length) {
					const next = inner[j + 1];
					text += next === 'n' ? '\n' : next === 't' ? '\t' : next;
					j += 2;
					continue;
				}
				text += inner[j];
				j++;
			}
			if (j >= inner.length) throw new Error(`a string of ${key} is not closed`);
			value = text;
			i = j + 1;
		} else {
			const rest = /^[^,\s)]+/.exec(inner.slice(i));
			if (!rest) throw new Error(`a value was expected for ${key}`);
			const raw = rest[0];
			if (raw === 'true' || raw === 'false') value = raw === 'true';
			else if (/^[-+]?(\d+\.?\d*|\.\d+)([eE][-+]?\d+)?$/.test(raw)) value = Number(raw);
			else throw new Error(`the value of ${key} cannot be read: ${raw}`);
			i += raw.length;
		}
		options.push({ key, value, offset });
		skip();
		if (i >= inner.length) break;
		if (inner[i] !== ',') throw new Error(`"," was expected after the value of ${key}`);
		i++;
	}
	return options;
}

/** The index of the bracket that closes the one at `start`, outside strings; -1 when none. */
function matchingBracket(text, start) {
	let depth = 0;
	let quote;
	for (let i = start; i < text.length; i++) {
		const c = text[i];
		if (quote) {
			if (c === '\\') i++;
			else if (c === quote) quote = undefined;
			continue;
		}
		if (c === '"') quote = c;
		else if (c === '[' || c === '{') depth++;
		else if (c === ']' || c === '}') {
			depth--;
			if (depth === 0) return i;
		}
	}
	return -1;
}

/** Whether two option values are the same, lists and objects by their JSON. */
export function sameValue(a, b) {
	if (Object.is(a, b)) return true;
	return typeof a === 'object' && typeof b === 'object' && JSON.stringify(a) === JSON.stringify(b);
}

/** A value as DIL writes it; a list or an object as JSON. */
export function printValue(value) {
	if (typeof value === 'object' && value !== null) return JSON.stringify(value);
	if (typeof value !== 'string') return String(value);
	if (value.includes('"') && !value.includes("'") && !value.includes('\n')) return `'${value}'`;
	return JSON.stringify(value);
}

export function printOptions(options) {
	return Object.entries(options)
		.map(([key, value]) => `${key}: ${printValue(value)}`)
		.join(', ');
}

/**
 * The last parenthesised group at depth 0 of `prefix` that ends it, outside
 * strings: `[start, end)` of its inner text, or undefined.
 */
function lastGroup(prefix) {
	let quote;
	let depth = 0;
	let start = -1;
	let found;
	for (let i = 0; i < prefix.length; i++) {
		const c = prefix[i];
		if (quote) {
			if (c === '\\' && quote === '"') i++;
			else if (c === quote) quote = undefined;
			continue;
		}
		if (QUOTES.has(c)) quote = c;
		else if (c === '(') {
			if (depth === 0) start = i;
			depth++;
		} else if (c === ')') {
			depth--;
			if (depth === 0 && start >= 0) found = [start + 1, i];
		}
	}
	if (!found || prefix.slice(found[1] + 1).trim() !== '') return undefined;
	return found;
}

/** The lines of the block of flow `flow`: `[first, end)`, or undefined. */
export function flowBlock(lines, flow) {
	const head = new RegExp(`^\\s*flow\\s+${escapeRegExp(flow)}(\\s|\\(|\\{|$)`);
	const first = lines.findIndex((line) => head.test(line));
	if (first < 0) return undefined;
	let end = first + 1;
	while (end < lines.length && !/^\s*flow\s/.test(lines[end])) end++;
	return [first, end];
}

const stepTail = (step) => new RegExp(`\\s+as\\s+${escapeRegExp(step)}(\\s*\\{)?\\s*$`);

/**
 * Where step `step` of flow `flow` is written: its line index, and the
 * options written there with the column (1-based) of each key.
 */
export function locateStep(lines, flow, step) {
	const block = flowBlock(lines, flow);
	if (!block) return undefined;
	const tail = stepTail(step);
	for (let index = block[0]; index < block[1]; index++) {
		const line = lines[index];
		// A comment never names a step.
		const code = line.replace(/^\s*#.*$/, '');
		const match = tail.exec(code);
		if (!match) continue;
		const prefix = code.slice(0, match.index);
		const group = lastGroup(prefix);
		const options = group ? parseOptions(prefix.slice(group[0], group[1])) : [];
		return {
			index,
			options: options.map((option) => ({ ...option, col: (group ? group[0] : 0) + option.offset + 1 }))
		};
	}
	return undefined;
}

/** The line of a step, with its options replaced by `options`. */
export function rewriteStepLine(line, step, options) {
	const match = stepTail(step).exec(line);
	if (!match) return line;
	const prefix = line.slice(0, match.index);
	const rest = line.slice(match.index);
	const group = lastGroup(prefix);
	const printed = printOptions(options);
	if (group) {
		const head = prefix.slice(0, group[0] - 1);
		return printed ? `${head}(${printed})${rest}` : `${head}${rest}`;
	}
	return printed ? `${prefix}(${printed})${rest}` : line;
}

/** Whether braces and strings are balanced; else the line of the first problem. */
export function syntaxProblem(text) {
	let quote;
	let quoteLine = 0;
	const open = [];
	const lines = text.split('\n');
	for (let n = 0; n < lines.length; n++) {
		const line = lines[n];
		for (let i = 0; i < line.length; i++) {
			const c = line[i];
			if (quote) {
				if (c === '\\' && quote === '"') i++;
				else if (c === quote) quote = undefined;
				continue;
			}
			if (c === '#') break;
			if (QUOTES.has(c)) {
				quote = c;
				quoteLine = n + 1;
			} else if (c === '{') open.push({ line: n + 1, col: i + 1 });
			else if (c === '}') {
				if (open.length === 0) return { line: n + 1, col: i + 1, message: 'syntax error: unexpected "}"' };
				open.pop();
			}
		}
		if (quote && quote !== '`') return { line: quoteLine, col: 1, message: 'syntax error: a string is not closed' };
	}
	if (quote) return { line: quoteLine, col: 1, message: 'syntax error: a string is not closed' };
	if (open.length > 0) {
		const last = open[open.length - 1];
		return { line: last.line, col: last.col, message: 'syntax error: "{" is not closed' };
	}
	if (!/^\s*flow\s/m.test(text)) return { line: 1, col: 1, message: 'the document has no flow' };
	return undefined;
}

const clone = (value) => structuredClone(value);

/**
 * The graph of `text`, read against the graph it was made from: the options
 * of every step are read from its line; a step or flow whose line is gone is
 * gone. Answers `{ graph }` or `{ problem }` when the text does not parse.
 */
export function readGraph(text, base) {
	const problem = syntaxProblem(text);
	if (problem) return { problem };
	const lines = text.split('\n');
	const graph = { flows: [], links: [] };
	try {
		for (const flow of base.flows) {
			if (!flowBlock(lines, flow.id)) continue;
			const steps = [];
			for (const step of flow.steps) {
				const where = locateStep(lines, flow.id, step.id);
				if (!where) continue;
				const next = clone(step);
				next.options = Object.fromEntries(where.options.map((option) => [option.key, option.value]));
				steps.push(next);
			}
			const ids = new Set(steps.map((step) => step.id));
			for (const step of steps) step.links = step.links.filter((link) => ids.has(link.target));
			graph.flows.push({ ...clone(flow), steps });
		}
	} catch (error) {
		return { problem: { line: 1, col: 1, message: `syntax error: ${error.message}` } };
	}
	const flows = new Map(graph.flows.map((flow) => [flow.id, flow]));
	graph.links = base.links.filter(
		(link) => flows.get(link.from)?.steps.some((step) => step.id === link.step) && flows.has(link.to)
	);
	return { graph };
}

/**
 * The canonical text of `graph`, made from the canonical text of the graph
 * it came from: the line of every step whose options differ is printed
 * again. Steps or flows that are gone keep their lines (the mock prints no
 * structure).
 */
export function canonicalOf(graph, baseCanonical) {
	const lines = baseCanonical.split('\n');
	for (const flow of graph.flows) {
		for (const step of flow.steps) {
			const where = locateStep(lines, flow.id, step.id);
			if (!where) continue;
			const written = Object.fromEntries(where.options.map((option) => [option.key, option.value]));
			if (sameOptions(written, step.options)) continue;
			lines[where.index] = rewriteStepLine(lines[where.index], step.id, step.options);
		}
	}
	return lines.join('\n');
}

function sameOptions(a, b) {
	const keys = Object.keys(a);
	return keys.length === Object.keys(b).length && keys.every((key) => sameValue(a[key], b[key]));
}

/**
 * The validation of `graph`, whose text is `text`: every option a step
 * sets must be in the catalog for its kind, of its type, at its minimum.
 */
export function validate(graph, text, catalog, checkedAt) {
	const diagnostics = [];
	const lines = text.split('\n');
	for (const flow of graph.flows) {
		for (const step of flow.steps) {
			if (!step.catalogKind) continue;
			const spec = catalog[step.function]?.steps.find((candidate) => candidate.kind === step.catalogKind);
			if (!spec) continue;
			let where;
			try {
				where = locateStep(lines, flow.id, step.id);
			} catch {
				where = undefined;
			}
			const at = (key) => {
				const option = where?.options.find((candidate) => candidate.key === key);
				return option ? { line: where.index + 1, col: option.col, length: key.length } : {};
			};
			for (const [key, value] of Object.entries(step.options)) {
				const option = spec.options.find((candidate) => candidate.name === key);
				let problem;
				// The catalog describes a list or an object as a string, and DIF takes both forms.
				const structured = typeof value === 'object' && value !== null;
				if (!option) problem = { code: 'unknown-option', message: `${step.function}: unknown option ${key}` };
				else if (structured && option.type === 'string') problem = undefined;
				else if (option.type === 'integer' && !Number.isInteger(value))
					problem = { code: 'invalid-option', message: `${step.function}: option ${key} must be a whole number` };
				else if (option.type === 'number' && typeof value !== 'number')
					problem = { code: 'invalid-option', message: `${step.function}: option ${key} must be a number` };
				else if (option.type === 'boolean' && typeof value !== 'boolean')
					problem = { code: 'invalid-option', message: `${step.function}: option ${key} must be true or false` };
				else if (option.minimum !== undefined && typeof value === 'number' && value < option.minimum)
					problem = { code: 'invalid-option', message: `${step.function}: option ${key} must be at least ${option.minimum}` };
				else if (option.enum && !option.enum.includes(value))
					problem = { code: 'invalid-option', message: `${step.function}: option ${key} must be one of ${option.enum.join(', ')}` };
				if (problem) diagnostics.push({ flow: flow.id, step: step.id, severity: 'error', ...problem, ...at(key), option: key });
			}
		}
	}
	return { valid: diagnostics.length === 0, diagnostics, checkedAt };
}

/** The validation of a text that does not parse. */
export function invalidText(problem, checkedAt) {
	return {
		valid: false,
		error: problem.message,
		diagnostics: [{ severity: 'error', code: 'syntax-error', message: problem.message, line: problem.line, col: problem.col }],
		checkedAt
	};
}

function sameLinks(a, b) {
	return JSON.stringify(a) === JSON.stringify(b);
}

/** What differs between two graphs, by identity (Changes of the contract). */
export function changesOf(from, to) {
	const before = new Map(from.flows.map((flow) => [flow.id, flow]));
	const after = new Map(to.flows.map((flow) => [flow.id, flow]));
	const changes = { flowsAdded: [], flowsRemoved: [], flowsChanged: [], steps: [] };
	for (const id of after.keys()) if (!before.has(id)) changes.flowsAdded.push(id);
	for (const id of before.keys()) if (!after.has(id)) changes.flowsRemoved.push(id);
	for (const [id, old] of before) {
		const next = after.get(id);
		if (!next) continue;
		let changed = old.name !== next.name || !sameOptions(old.options ?? {}, next.options ?? {});
		const oldSteps = new Map(old.steps.map((step) => [step.id, step]));
		const newSteps = new Map(next.steps.map((step) => [step.id, step]));
		for (const [stepId, step] of newSteps) {
			const was = oldSteps.get(stepId);
			if (!was) {
				changes.steps.push({ flow: id, step: stepId, change: 'added' });
				changed = true;
				continue;
			}
			const keys = [...new Set([...Object.keys(was.options), ...Object.keys(step.options)])]
				.filter((key) => !sameValue(was.options[key], step.options[key]))
				.sort();
			const other = was.uri !== step.uri || was.kind !== step.kind || !sameLinks(was.links, step.links);
			if (keys.length > 0 || other) {
				const change = { flow: id, step: stepId, change: 'changed', options: keys };
				if (other) change.other = true;
				changes.steps.push(change);
				changed = true;
			}
		}
		for (const stepId of oldSteps.keys()) {
			if (!newSteps.has(stepId)) {
				changes.steps.push({ flow: id, step: stepId, change: 'removed' });
				changed = true;
			}
		}
		if (changed) changes.flowsChanged.push(id);
	}
	return changes;
}

/** A line diff of two texts: every line of both, in order (DiffLine of the contract). */
export function lineDiff(fromText, toText) {
	const a = fromText.split('\n');
	const b = toText.split('\n');
	const n = a.length;
	const m = b.length;
	// The longest common subsequence, from the end.
	const lcs = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
	for (let i = n - 1; i >= 0; i--) {
		for (let j = m - 1; j >= 0; j--) {
			lcs[i][j] = a[i] === b[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1]);
		}
	}
	const lines = [];
	let i = 0;
	let j = 0;
	while (i < n || j < m) {
		if (i < n && j < m && a[i] === b[j]) {
			lines.push({ op: 'equal', text: a[i], oldLine: i + 1, newLine: j + 1 });
			i++;
			j++;
		} else if (i < n && (j >= m || lcs[i + 1][j] >= lcs[i][j + 1])) {
			// What goes comes before what replaces it.
			lines.push({ op: 'remove', text: a[i], oldLine: i + 1 });
			i++;
		} else {
			lines.push({ op: 'add', text: b[j], newLine: j + 1 });
			j++;
		}
	}
	return {
		lines,
		added: lines.filter((line) => line.op === 'add').length,
		removed: lines.filter((line) => line.op === 'remove').length
	};
}

/**
 * The one-flow program the mock gives the integrations of slice 1. With
 * `structured`, a step between the two sets an option to a list, as a few
 * real documents do: `setheader(name: "currencies", value: ["EUR", "USD"])`.
 */
export function simpleProgram(id, name, period, structured = false) {
	const between = {
		id: 'currencies',
		kind: 'action',
		function: 'setheader',
		catalogKind: 'action',
		uri: 'setheader',
		options: { name: 'currencies', value: ['EUR', 'USD'] },
		links: [{ target: 'show', kind: 'next' }]
	};
	const canonical = [
		`flow main(name: ${printValue(name)}) {`,
		`  timer:${id}(period: ${period}) as tick`,
		...(structured ? [`    -> setheader(${printOptions(between.options)}) as currencies`] : []),
		'    -> log(showBody: true) as show',
		'}',
		''
	].join('\n');
	const graph = {
		flows: [
			{
				id: 'main',
				name,
				source: 'tick',
				entry: true,
				steps: [
					{
						id: 'tick',
						kind: 'source',
						function: 'timer',
						catalogKind: 'source',
						uri: `timer:${id}`,
						options: { period },
						links: [{ target: structured ? 'currencies' : 'show', kind: 'next' }]
					},
					...(structured ? [between] : []),
					{
						id: 'show',
						kind: 'sink',
						function: 'log',
						catalogKind: 'action',
						uri: 'log',
						options: { showBody: true },
						links: []
					}
				]
			}
		],
		links: []
	};
	return { canonical, graph };
}
