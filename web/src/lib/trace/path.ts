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
 * The transitions that make the path of the execution (`trace.exec`). A
 * trace read with `related` holds every execution of the message on its
 * instance. The path keeps the execution itself and those linked to it by
 * `parent`: upstream, the executions it came from (not across a `replayed`
 * transition: a replay did not come from its original); downstream, those it
 * reached by queues and flow links (never another replay of the message).
 * So the original does not light what a replay of it did, and a replay does
 * not light the original.
 */
export function pathTransitions(trace: Trace): TraceTransition[] {
	const execOf = (transition: TraceTransition) => transition.exec ?? transition.state;
	const groups = new Map<string, TraceTransition[]>();
	for (const transition of trace.transitions) {
		const list = groups.get(execOf(transition)) ?? [];
		list.push(transition);
		groups.set(execOf(transition), list);
	}
	const owner = new Map<string, string>();
	for (const transition of trace.transitions) owner.set(transition.state, execOf(transition));
	const selected = groups.has(trace.exec) ? trace.exec : undefined;
	// A trace without the selected execution among its transitions (a Factory before `exec`): all of it.
	if (selected === undefined) return trace.transitions;

	const kept = new Set<string>([selected]);
	// Upstream: the execution each parent belongs to, unless the step is a replay.
	const up = [selected];
	while (up.length > 0) {
		const exec = up.pop()!;
		for (const transition of groups.get(exec) ?? []) {
			if (transition.status === 'replayed' || !transition.parent) continue;
			const from = owner.get(transition.parent);
			if (from && !kept.has(from)) {
				kept.add(from);
				up.push(from);
			}
		}
	}
	// Downstream: executions whose transitions have a parent in what is kept, replays excepted.
	const replays = new Set([...groups].filter(([, list]) => list[0]?.status === 'replayed').map(([exec]) => exec));
	let grew = true;
	while (grew) {
		grew = false;
		for (const [exec, list] of groups) {
			if (kept.has(exec) || replays.has(exec)) continue;
			if (list.some((transition) => transition.parent && kept.has(owner.get(transition.parent) ?? ''))) {
				kept.add(exec);
				grew = true;
			}
		}
	}
	return trace.transitions.filter((transition) => kept.has(execOf(transition)));
}

/** The key of a message path between flows, as the integration canvas names its edges' sources. */
export const flowLinkKey = (from: string, step: string, to: string) => `${from}/${step}->${to}`;

/**
 * The message paths between flows the execution took: a transition that
 * came into a flow from another (its parent is in another flow) took the
 * link from the step of that parent; when the parent is not the sending
 * step (a flow link answers from inside its call), the only link between
 * the two flows. Keys are `flowLinkKey`.
 */
export function takenFlowLinks(
	transitions: readonly TraceTransition[],
	links: readonly { from: string; step: string; to: string }[]
): Set<string> {
	const byState = new Map(transitions.map((transition) => [transition.state, transition]));
	const taken = new Set<string>();
	for (const transition of transitions) {
		const parent = transition.parent ? byState.get(transition.parent) : undefined;
		if (!parent || parent.flow === transition.flow) continue;
		const between = links.filter((link) => link.from === parent.flow && link.to === transition.flow);
		const exact = between.find((link) => link.step === parent.step);
		const link = exact ?? (between.length === 1 ? between[0] : undefined);
		if (link) taken.add(flowLinkKey(link.from, link.step, link.to));
	}
	return taken;
}

/**
 * The links between the steps of a flow the execution took, by their index
 * in the sending step's links: a transition whose parent is a step of the
 * same flow came along a link from it to this step; a router's `routed`
 * transition names the link it took. Keys are `step->target#index`, the ids
 * of the flow canvas's edges.
 */
export function takenStepLinks(
	transitions: readonly TraceTransition[],
	flow: string,
	steps: readonly { id: string; links: readonly { target: string }[] }[]
): Set<string> {
	const byState = new Map(transitions.map((transition) => [transition.state, transition]));
	const byId = new Map(steps.map((step) => [step.id, step]));
	const taken = new Set<string>();
	for (const transition of transitions) {
		if (transition.flow !== flow || !transition.step) continue;
		const parent = transition.parent ? byState.get(transition.parent) : undefined;
		if (!parent || parent.flow !== flow || !parent.step || parent.step === transition.step) continue;
		const sender = byId.get(parent.step);
		if (!sender) continue;
		sender.links.forEach((link, index) => {
			if (link.target !== transition.step) return;
			// A router says which of its links it took.
			if (parent.link !== undefined && parent.link !== index) return;
			taken.add(`${parent.step}->${link.target}#${index}`);
		});
	}
	return taken;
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
