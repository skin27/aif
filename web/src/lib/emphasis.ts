// When a count that changed is briefly emphasised. A console that stays open
// all day must make a change noticeable without making a busy tile glow.

/**
 * `none`: never, for a gauge such as In flight, which moves all the time.
 * `every`: every increase, for what needs a look, such as Failed.
 * `calm`: a change, at most once per `calmMs`, for a steady climb such as Processed.
 */
export type Emphasis = 'none' | 'every' | 'calm';

/** How long a `calm` count stays unmarked after it was marked. */
export const CALM_MS = 5000;

export interface Change {
	previous: number;
	next: number;
	/** Now, in milliseconds. */
	now: number;
	/** When this count was last marked, in milliseconds; `undefined` when never. */
	lastMarkedAt: number | undefined;
}

/** Whether this change is marked. */
export function marks(emphasis: Emphasis, change: Change, calmMs = CALM_MS): boolean {
	const { previous, next, now, lastMarkedAt } = change;
	switch (emphasis) {
		case 'none':
			return false;
		case 'every':
			return next > previous;
		case 'calm':
			return next !== previous && (lastMarkedAt === undefined || now - lastMarkedAt >= calmMs);
	}
}
