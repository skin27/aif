// How numbers and times read on a tile. The interface is English, so the
// locale is fixed: the same digits for everyone looking at the same console.

const LOCALE = 'en-US';

/** Counts above this are shown compact; the exact number stays available. */
export const COMPACT_ABOVE = 10_000;

const exact = new Intl.NumberFormat(LOCALE, { maximumFractionDigits: 0 });

// Truncated, not rounded: a cumulative count never reads higher than it is.
const compact = new Intl.NumberFormat(LOCALE, {
	notation: 'compact',
	maximumFractionDigits: 1,
	roundingMode: 'trunc'
});

function whole(value: number): number {
	return Number.isFinite(value) ? Math.trunc(value) : 0;
}

/** `12,345`: every digit, grouped. */
export function formatExact(value: number): string {
	return exact.format(whole(value));
}

/** `9,876` up to 10,000, `12.3K` and `4.5M` above. */
export function formatCount(value: number): string {
	const n = whole(value);
	return Math.abs(n) > COMPACT_ABOVE ? compact.format(n) : exact.format(n);
}

/** Whether `formatCount` shortens this value. */
export function isCompact(value: number): boolean {
	return Math.abs(whole(value)) > COMPACT_ABOVE;
}

const clock = new Intl.DateTimeFormat(LOCALE, {
	hour: '2-digit',
	minute: '2-digit',
	second: '2-digit',
	hour12: false
});

const minuteClock = new Intl.DateTimeFormat(LOCALE, {
	hour: '2-digit',
	minute: '2-digit',
	hour12: false
});

/** `14:32:07`, in the time zone of the viewer. */
export function formatClock(date: Date): string {
	return clock.format(date);
}

/** `14:32`, in the time zone of the viewer. */
export function formatMinute(date: Date): string {
	return minuteClock.format(date);
}

/** `2026-12-06 14:32:07`, in the time zone of the viewer; the clock alone on the day it is now. */
export function formatWhen(date: Date, now: Date = new Date()): string {
	const day = (value: Date) =>
		`${value.getFullYear()}-${String(value.getMonth() + 1).padStart(2, '0')}-${String(value.getDate()).padStart(2, '0')}`;
	return day(date) === day(now) ? formatClock(date) : `${day(date)} ${formatClock(date)}`;
}

/** How long ago, in words short enough for a banner: `moments ago`, `40 s ago`, `3 min ago`, `2 h ago`. */
export function formatAge(milliseconds: number): string {
	const seconds = Math.max(0, Math.floor(milliseconds / 1000));
	if (seconds < 5) return 'moments ago';
	if (seconds < 60) return `${seconds} s ago`;
	const minutes = Math.floor(seconds / 60);
	if (minutes < 60) return `${minutes} min ago`;
	const hours = Math.floor(minutes / 60);
	if (hours < 48) return `${hours} h ago`;
	return `${Math.floor(hours / 24)} d ago`;
}
