// The words for the states of the contract. A state is always shown as a word
// with a shape beside it; the colour of the shape only repeats what they say.

import type { IntegrationState } from './api/types.ts';

export const STATE_LABEL: Record<IntegrationState, string> = {
	stopped: 'Stopped',
	starting: 'Starting',
	running: 'Running',
	degraded: 'Degraded',
	failed: 'Failed',
	stopping: 'Stopping'
};
