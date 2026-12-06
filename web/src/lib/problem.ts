// How a Problem reads in one line, and how long to wait before a read that
// failed is tried again.

import type { Problem } from './api/types.ts';

/**
 * The title and the detail of a problem. A real Factory's title can be as
 * short as the HTTP status text; the detail says what happened.
 */
export function describeProblem(problem: Pick<Problem, 'title' | 'detail'>): string {
	return problem.detail ? `${problem.title}: ${problem.detail}` : problem.title;
}

/** The wait before try `attempt` (1, 2, ...) of a read that failed: 1 s, 2 s, 4 s, ... at most `longest`. */
export function backoff(attempt: number, first = 1000, longest = 15_000): number {
	return Math.min(first * 2 ** Math.max(0, attempt - 1), longest);
}
