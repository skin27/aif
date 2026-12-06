import { describe, expect, it } from 'vitest';
import type { DiffLine } from '../api/types.ts';
import { foldDiff, type DiffRow } from './diff.ts';

function equal(from: number, count: number): DiffLine[] {
	return Array.from({ length: count }, (_, i) => ({ op: 'equal', text: `line ${from + i}`, oldLine: from + i, newLine: from + i }));
}

/** A row in short: `=3` an equal line, `-`/`+` a change, `[5]` a fold of five lines. */
function shape(rows: DiffRow[]): string[] {
	return rows.map((row) =>
		row.type === 'fold' ? `[${row.lines.length}]` : row.line.op === 'equal' ? `=${row.line.oldLine}` : row.line.op === 'add' ? '+' : '-'
	);
}

describe('folding a diff', () => {
	it('keeps three lines of context around a change and folds the rest', () => {
		const lines: DiffLine[] = [
			...equal(1, 10),
			{ op: 'remove', text: 'old', oldLine: 11 },
			{ op: 'add', text: 'new', newLine: 11 },
			...equal(12, 10)
		];

		expect(shape(foldDiff(lines))).toEqual(['[7]', '=8', '=9', '=10', '-', '+', '=12', '=13', '=14', '[7]']);
	});

	it('keeps a short run between two changes whole', () => {
		const lines: DiffLine[] = [
			{ op: 'add', text: 'a', newLine: 1 },
			...equal(1, 7),
			{ op: 'add', text: 'b', newLine: 9 }
		];

		// 7 equal lines, 3 + 3 kept: one hidden line is not worth a fold.
		expect(shape(foldDiff(lines))).toEqual(['+', '=1', '=2', '=3', '=4', '=5', '=6', '=7', '+']);
	});

	it('folds the middle of a long run between two changes', () => {
		const lines: DiffLine[] = [{ op: 'add', text: 'a', newLine: 1 }, ...equal(1, 20), { op: 'add', text: 'b', newLine: 22 }];

		expect(shape(foldDiff(lines))).toEqual(['+', '=1', '=2', '=3', '[14]', '=18', '=19', '=20', '+']);
	});

	it('folds two identical texts to one row', () => {
		expect(shape(foldDiff(equal(1, 30)))).toEqual(['[30]']);
		expect(shape(foldDiff(equal(1, 3)))).toEqual(['=1', '=2', '=3']);
	});

	it('shows a fold the user opened, by its key', () => {
		const lines: DiffLine[] = [...equal(1, 10), { op: 'add', text: 'x', newLine: 11 }];
		const rows = foldDiff(lines);
		const fold = rows[0];
		expect(fold?.type).toBe('fold');

		const opened = foldDiff(lines, {}, new Set([fold?.type === 'fold' ? fold.key : '']));
		expect(shape(opened)).toEqual(['=1', '=2', '=3', '=4', '=5', '=6', '=7', '=8', '=9', '=10', '+']);
	});

	it('takes the context and the smallest fold as options', () => {
		const lines: DiffLine[] = [...equal(1, 6), { op: 'remove', text: 'x', oldLine: 7 }];

		expect(shape(foldDiff(lines, { context: 1, minimum: 2 }))).toEqual(['[5]', '=6', '-']);
	});

	it('answers nothing for nothing', () => {
		expect(foldDiff([])).toEqual([]);
	});
});
