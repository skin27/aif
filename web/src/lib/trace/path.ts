// Lighting the path of an execution: from its transitions, which flows it
// went through (the integration canvas) and which steps of a flow (a flow
// canvas), each with when it started, how long it took and how it ended,
// and for one that failed, its error as the runtime wrote it. Pure, tested
// without a browser.

import type { Trace, TraceTransition } from '../api/types.ts';

/** How a node of the path ended, for its shape and its word. */
export type PathOutcome = 'ok' | 'failed' | 'caught' | 'passed';

export interface LitNode {
	outcome: PathOutcome;
	/** DIF's status of the last transition at the node, such as `completed` or `failed`. */
	status: string;
	/** When it was first reached. */
	time: string;
	/** How long it took: the steps' own durations summed, or for a flow from its first start to its last end. */
	durationMs?: number;
	/** For one that failed: the error, untrusted text from the runtime. */
	error?: string;
	/** The state to open for it: the last state it made (its output, or the message as it failed). */
	state?: string;
	/** Every state it made, in log order: a step in a loop or a retry makes several. */
	states: string[];
	/** How many transitions the node had. */
	transitions: number;
}

/** The words for DIF's statuses of a transition; one it does not list reads as it is. */
export const TRANSITION_LABEL: Record<string, string> = {
	received: 'Received',
	completed: 'Completed',
	routed: 'Routed',
	failed: 'Failed',
	caught: 'Caught',
	replayed: 'Replayed',
	gathered: 'Gathered',
	'exchange.completed': 'Ended: completed',
	'exchange.failed': 'Ended: failed',
	'exchange.handled': 'Ended: handled',
	'exchange.rolled_back': 'Ended: rolled back',
	'exchange.rollback_failed': 'Ended: rollback failed'
};

export function transitionLabel(status: string): string {
	return TRANSITION_LABEL[status] ?? status;
}

export const OUTCOME_LABEL: Record<PathOutcome, string> = {
	ok: 'Completed',
	failed: 'Failed',
	caught: 'Caught',
	passed: 'Passed'
};

function outcomeOf(statuses: readonly string[]): PathOutcome {
	if (statuses.includes('failed') || statuses.includes('exchange.failed') || statuses.includes('exchange.rollback_failed')) return 'failed';
	if (statuses.includes('caught')) return 'caught';
	if (statuses.some((status) => status === 'completed' || status === 'routed' || status.startsWith('exchange.'))) return 'ok';
	return 'passed';
}

/**
 * The transitions that make the path of the execution. A trace read with
 * `related` holds every execution of the message on its instance, replays
 * included: an execution that began with `replayed` is another run of the
 * message, and is left out unless `replays` says to keep it.
 */
export function pathTransitions(trace: Trace, replays = false): TraceTransition[] {
	if (replays) return trace.transitions;
	const replayed = new Set<string>();
	const seen = new Set<string>();
	for (const transition of trace.transitions) {
		const exec = transition.exec ?? transition.state;
		// The first transition of an execution says how it began.
		if (!seen.has(exec)) {
			seen.add(exec);
			if (transition.status === 'replayed') replayed.add(exec);
		}
	}
	if (replayed.size === 0) return trace.transitions;
	return trace.transitions.filter((transition) => !replayed.has(transition.exec ?? transition.state));
}

function lit(transitions: readonly TraceTransition[], span: boolean): LitNode {
	const statuses = transitions.map((transition) => transition.status);
	const outcome = outcomeOf(statuses);
	const last = transitions[transitions.length - 1]!;
	const failed = [...transitions].reverse().find((transition) => transition.error && (transition.status === 'failed' || transition.status === 'caught'));
	const times = transitions.map((transition) => Date.parse(transition.time)).filter((time) => !Number.isNaN(time));
	const first = transitions.reduce((earliest, transition) => (transition.time < earliest ? transition.time : earliest), transitions[0]!.time);
	const node: LitNode = {
		outcome,
		status: last.status,
		time: first,
		states: transitions.map((transition) => transition.state),
		state: last.state,
		transitions: transitions.length
	};
	if (span && times.length > 0) {
		const ends = transitions.map((transition) => Date.parse(transition.time) + (transition.durationMs ?? 0)).filter((time) => !Number.isNaN(time));
		node.durationMs = Math.max(0, Math.max(...ends) - Math.min(...times));
	} else {
		const durations = transitions.map((transition) => transition.durationMs).filter((value): value is number => typeof value === 'number');
		if (durations.length > 0) node.durationMs = durations.reduce((sum, value) => sum + value, 0);
	}
	const error = failed?.error ?? transitions.find((transition) => transition.error)?.error;
	if (error && (outcome === 'failed' || outcome === 'caught')) node.error = error;
	return node;
}

/** The flows the execution went through, each lit with how it went there. */
export function flowPath(transitions: readonly TraceTransition[]): Map<string, LitNode> {
	const byFlow = new Map<string, TraceTransition[]>();
	for (const transition of transitions) {
		const list = byFlow.get(transition.flow) ?? [];
		list.push(transition);
		byFlow.set(transition.flow, list);
	}
	return new Map([...byFlow].map(([flow, list]) => [flow, lit(list, true)]));
}

/** The steps of one flow the execution went through, each lit. Transitions of the exchange (no step) are left out. */
export function stepPath(transitions: readonly TraceTransition[], flow: string): Map<string, LitNode> {
	const byStep = new Map<string, TraceTransition[]>();
	for (const transition of transitions) {
		if (transition.flow !== flow || !transition.step) continue;
		const list = byStep.get(transition.step) ?? [];
		list.push(transition);
		byStep.set(transition.step, list);
	}
	return new Map([...byStep].map(([step, list]) => [step, lit(list, false)]));
}

/** The transitions of one step of one flow, in log order: what the inspector picks a state from. */
export function stepTransitions(transitions: readonly TraceTransition[], flow: string, step: string): TraceTransition[] {
	return transitions.filter((transition) => transition.flow === flow && transition.step === step);
}

/** A lit node in words, for its label: "completed in 4 ms" or "failed after 12 ms: <error>". */
export function litSentence(node: LitNode, formatDuration: (ms: number | undefined) => string): string {
	const took = node.durationMs !== undefined ? formatDuration(node.durationMs) : undefined;
	switch (node.outcome) {
		case 'failed':
			return `failed${took ? ` after ${took}` : ''}${node.error ? `: ${node.error}` : ''}`;
		case 'caught':
			return `caught a failure${took ? ` in ${took}` : ''}${node.error ? `: ${node.error}` : ''}`;
		case 'ok': {
			// A flow ends with its exchange's transition: "completed", not "ended: completed".
			const word = node.status.startsWith('exchange.') ? node.status.slice('exchange.'.length).replace('_', ' ') : transitionLabel(node.status).toLowerCase();
			return `${word}${took ? ` in ${took}` : ''}`;
		}
		default:
			return `passed${took ? ` in ${took}` : ''}`;
	}
}
