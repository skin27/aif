// The UrlMirror of the running app: the address bar, through SvelteKit's
// router so that its idea of the URL stays right.

import { goto } from '$app/navigation';
import type { UrlMirror } from './ui.svelte.ts';

/**
 * Writes replace the current history entry and are gathered for `delay`
 * milliseconds: typing in the search box is one URL change, not one per key.
 */
export function addressBar(delay = 150): UrlMirror {
	let waiting: URLSearchParams | undefined;
	let timer: ReturnType<typeof setTimeout> | undefined;

	return {
		// A write that has not reached the address bar yet is already the truth.
		read: () => new URLSearchParams(waiting ?? window.location.search),

		write(query) {
			waiting = new URLSearchParams(query);
			clearTimeout(timer);
			timer = setTimeout(() => {
				const url = new URL(window.location.href);
				url.search = waiting?.toString() ?? '';
				waiting = undefined;
				// `reset: false` leaves the focus in the search box and the scroll where it is.
				void goto(url, { replace: true, reset: false }).catch(() => {});
			}, delay);
		}
	};
}
