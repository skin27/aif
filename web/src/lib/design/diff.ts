// Folding of a line diff: long runs of equal lines are collapsed to a row
// that says how many lines it hides, with a few lines of context kept on
// each side of a change. Pure, tested without a browser.

import type { DiffLine } from '../api/types.ts';

export type DiffRow =
	| { type: 'line'; line: DiffLine }
	| {
			type: 'fold';
			/** A stable key for this fold within one diff, for "show" state. */
			key: string;
			/** The lines it hides, in order. */
			lines: DiffLine[];
	  };

export interface FoldOptions {
	/** Equal lines kept next to a change, on each side. */
	context?: number;
	/** A run is folded only when it would hide at least this many lines. */
	minimum?: number;
}

/**
 * The rows to show for `lines`. `open` holds the keys of folds the user
 * opened: their lines are shown instead.
 */
export function foldDiff(
	lines: readonly DiffLine[],
	{ context = 3, minimum = 4 }: FoldOptions = {},
	open: ReadonlySet<string> = new Set()
): DiffRow[] {
	const rows: DiffRow[] = [];
	let index = 0;
	while (index < lines.length) {
		const line = lines[index]!;
		if (line.op !== 'equal') {
			rows.push({ type: 'line', line });
			index += 1;
			continue;
		}
		let end = index;
		while (end < lines.length && lines[end]!.op === 'equal') end += 1;
		const run = lines.slice(index, end);
		// Context only on a side where there is a change.
		const before = index > 0 ? context : 0;
		const after = end < lines.length ? context : 0;
		const hidden = run.length - before - after;
		const key = `${index}-${end}`;
		if (hidden >= minimum && !open.has(key)) {
			for (const kept of run.slice(0, before)) rows.push({ type: 'line', line: kept });
			rows.push({ type: 'fold', key, lines: run.slice(before, run.length - after) });
			for (const kept of run.slice(run.length - after)) rows.push({ type: 'line', line: kept });
		} else {
			for (const kept of run) rows.push({ type: 'line', line: kept });
		}
		index = end;
	}
	return rows;
}
