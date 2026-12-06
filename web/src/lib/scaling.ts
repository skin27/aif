// What scaling, rollouts and instances look like on the page, as pure
// functions of what the Factory says: the bounds and the state of a scale
// control, the progress of a rollout, the outcome of one that did not
// complete, the validation of the bounds form, and the facts of a scale
// proposal.
//
// A Factory of slice 3 sends no `scaling` and no `rollout`: everything here
// takes them as possibly absent, and then shows nothing rather than guessing.

import type {
	ChangeRequest,
	Instance,
	IntegrationSummary,
	Replicas,
	Rollout,
	Scaling
} from './api/types.ts';

/** The most instances the contract lets anyone ask for. */
export const MOST_REPLICAS = 100;

function isCount(value: unknown): value is number {
	return typeof value === 'number' && Number.isInteger(value) && value >= 0;
}

/**
 * The scaling of a summary (or of a review), or `undefined` when the Factory
 * sends none (slice 3) or it is not readable.
 */
export function scalingOf(holder: { scaling?: unknown } | undefined): Scaling | undefined {
	const scaling = holder?.scaling as Partial<Scaling> | undefined;
	if (typeof scaling !== 'object' || scaling === null) return undefined;
	if (scaling.class !== 'singleton' && scaling.class !== 'scalable') return undefined;
	if (!isCount(scaling.minReplicas) || !isCount(scaling.maxReplicas)) return undefined;
	return scaling as Scaling;
}

/** The rollout of a summary, or `undefined` when there is none or it is not readable. */
export function rolloutOf(holder: { rollout?: unknown } | undefined): Rollout | undefined {
	const rollout = holder?.rollout as Partial<Rollout> | undefined;
	if (typeof rollout !== 'object' || rollout === null) return undefined;
	if (!isCount(rollout.toVersion) || typeof rollout.phase !== 'string') return undefined;
	return rollout as Rollout;
}

/** One line on why an integration runs one instance only. */
export function singletonReason(scaling: Scaling): string {
	return scaling.reason
		? `It runs one instance only: ${scaling.reason}.`
		: 'It runs one instance only: a source of it fires or polls by itself.';
}

/** The class and bounds in words, such as "Scalable, 1 to 5 instances". */
export function describeScaling(scaling: Scaling): string {
	if (scaling.class === 'singleton') return `Singleton. ${singletonReason(scaling)}`;
	const { minReplicas: min, maxReplicas: max } = scaling;
	return min === max
		? `Scalable, bounds ${min} to ${max}: exactly ${min} ${min === 1 ? 'instance' : 'instances'}`
		: `Scalable, ${min} to ${max} instances`;
}

/** What a scale control shows and allows. */
export type ScaleControlState =
	| { shown: false }
	| {
			shown: true;
			/** The number of instances wanted; `undefined` when it is not known here. */
			value?: number;
			min: number;
			max: number;
			/** What one step down asks for; `undefined` when there is no step down. */
			less?: number;
			/** What one step up asks for. */
			more?: number;
			/** Why the control cannot be used, when it cannot. */
			disabled?: string;
	  };

/**
 * The state of a scale control: shown when the Factory says how the
 * integration scales, disabled for a singleton (with the reason) and when
 * the number wanted is not known, each step within the bounds. A number
 * outside the bounds (they changed meanwhile) steps back into them.
 */
export function scaleControl(scaling: Scaling | undefined, value: number | undefined): ScaleControlState {
	if (!scaling) return { shown: false };
	const min = Math.max(1, scaling.minReplicas);
	const max = Math.max(min, Math.min(MOST_REPLICAS, scaling.maxReplicas));
	if (scaling.class === 'singleton') return { shown: true, value, min, max, disabled: singletonReason(scaling) };
	if (value === undefined) {
		return {
			shown: true,
			min,
			max,
			disabled: 'Stopped: the Factory does not say how many instances it starts at the next Play.'
		};
	}
	return {
		shown: true,
		value,
		min,
		max,
		less: value > min ? Math.min(value - 1, max) : undefined,
		more: value < max ? Math.max(value + 1, min) : undefined
	};
}

/** What a key asks of a scale control (a spin button): the number to ask for, or `undefined`. */
export function scaleKey(state: ScaleControlState, key: string): number | undefined {
	if (!state.shown || state.disabled || state.value === undefined) return undefined;
	switch (key) {
		case 'ArrowUp':
		case 'ArrowRight':
			return state.more;
		case 'ArrowDown':
		case 'ArrowLeft':
			return state.less;
		case 'Home':
			return state.value === state.min ? undefined : state.min;
		case 'End':
			return state.value === state.max ? undefined : state.max;
		default:
			return undefined;
	}
}

/** How far a rollout is: the versions, and how many instances of the new one are ready of how many wanted. */
export interface RolloutProgress {
	from?: number;
	to: number;
	/** Ready instances of the new version; `undefined` when the instances are not known. */
	done?: number;
	/** How many instances should run. */
	of: number;
}

/**
 * The progress of a rollout that is under way, from the summary's rollout
 * and replicas and, when they are known, the instances (only they say which
 * version each runs). `undefined` when nothing rolls out.
 */
export function rolloutProgress(
	rollout: Rollout | undefined,
	replicas: Replicas | undefined,
	instances: readonly Instance[] | undefined
): RolloutProgress | undefined {
	if (!rollout || rollout.phase !== 'progressing') return undefined;
	const of = Math.max(1, replicas?.desired ?? 1);
	const progress: RolloutProgress = { to: rollout.toVersion, of };
	if (rollout.fromVersion !== undefined) progress.from = rollout.fromVersion;
	if (instances) {
		const ready = instances.filter((instance) => instance.version === rollout.toVersion && instance.state === 'ready').length;
		progress.done = Math.min(ready, of);
	}
	return progress;
}

/** A progress in a few words, such as "v3 → v4, 2 of 3". */
export function progressLabel(progress: RolloutProgress): string {
	const versions = progress.from !== undefined ? `v${progress.from} → v${progress.to}` : `v${progress.to}`;
	return progress.done === undefined ? `${versions}, rolling out` : `${versions}, ${progress.done} of ${progress.of}`;
}

/** The same for a screen reader, in words. */
export function progressSentence(progress: RolloutProgress): string {
	const versions =
		progress.from !== undefined ? `from version ${progress.from} to version ${progress.to}` : `version ${progress.to}`;
	return progress.done === undefined
		? `Rolling out ${versions}.`
		: `Rolling out ${versions}: ${progress.done} of ${progress.of} ${progress.of === 1 ? 'instance' : 'instances'} ready.`;
}

export const ROLLOUT_PHASE_LABEL: Record<Rollout['phase'], string> = {
	progressing: 'Rolling out',
	complete: 'Complete',
	reverted: 'Reverted',
	failed: 'Failed'
};

/**
 * One line on a rollout that did not complete, for the tile until the next
 * deploy: which version went back to which, and why. `undefined` otherwise.
 * The reason may quote a runtime's error: it is text, never markup.
 */
export function rolloutOutcome(rollout: Rollout | undefined): string | undefined {
	if (!rollout) return undefined;
	const why = rollout.reason ? `: ${rollout.reason}` : '';
	if (rollout.phase === 'reverted') {
		const back = rollout.fromVersion !== undefined ? `, back to v${rollout.fromVersion}` : '';
		return `v${rollout.toVersion} was reverted${back}${why}`;
	}
	if (rollout.phase === 'failed') return `v${rollout.toVersion} did not start${why}`;
	return undefined;
}

/**
 * The rollout to show for an integration, from the one shown before and the
 * new summary. A summary carries a rollout while it progresses and after one
 * that did not complete, but none once it completed: one seen progressing
 * that is gone while its version is deployed completed, and is kept as
 * `complete`, ended when that was seen (`at`). Anything else that is gone
 * (another deploy) is forgotten.
 */
export function rememberRollout(
	previous: Rollout | undefined,
	summary: Pick<IntegrationSummary, 'rollout' | 'version'>,
	at: string
): Rollout | undefined {
	const current = rolloutOf(summary);
	if (current) return current;
	if (!previous || summary.version !== previous.toVersion) return undefined;
	if (previous.phase === 'progressing') return { ...previous, phase: 'complete', endedAt: at };
	return previous.phase === 'complete' ? previous : undefined;
}

/** The bounds form as typed, and what is wrong with it. */
export interface ScalingForm {
	value?: { minReplicas: number; maxReplicas: number };
	errors: { min?: string; max?: string };
}

function readCount(text: string, name: string): { value?: number; error?: string } {
	const trimmed = text.trim();
	if (trimmed === '') return { error: `${name} is required.` };
	if (!/^\d+$/.test(trimmed)) return { error: `${name} is a whole number.` };
	const value = Number(trimmed);
	if (value < 1 || value > MOST_REPLICAS) return { error: `${name} is from 1 to ${MOST_REPLICAS}.` };
	return { value };
}

/**
 * Checks the bounds as typed, as the contract asks: whole numbers from 1 to
 * 100, the least not above the most. Whether a singleton may have more than
 * one is the Factory's to say (409 `singleton`): it knows the class.
 */
export function validateScaling(minText: string, maxText: string): ScalingForm {
	const min = readCount(minText, 'The least');
	const max = readCount(maxText, 'The most');
	const errors: ScalingForm['errors'] = {};
	if (min.error) errors.min = min.error;
	if (max.error) errors.max = max.error;
	if (min.value !== undefined && max.value !== undefined && min.value > max.value) {
		errors.max = `The most is at least the least (${min.value}).`;
	}
	if (errors.min || errors.max || min.value === undefined || max.value === undefined) return { errors };
	return { value: { minReplicas: min.value, maxReplicas: max.value }, errors };
}

/** What a scale proposal changes: the replicas from and to, and the scaling, as the Factory reviewed them. */
export interface ScaleFacts {
	from?: number;
	to?: number;
	scaling?: Scaling;
	/** One line on the class and bounds. */
	scalingText?: string;
	/** For a singleton: why it runs one instance only. */
	singleton?: string;
	/** The number asked for lies outside the bounds the review shows. */
	outside: boolean;
}

export function scaleFacts(change: Pick<ChangeRequest, 'kind' | 'replicas' | 'review'>): ScaleFacts {
	const review = change.review;
	const scaling = scalingOf(review);
	const to = review.toReplicas ?? change.replicas;
	const facts: ScaleFacts = { outside: false };
	if (review.fromReplicas !== undefined) facts.from = review.fromReplicas;
	if (to !== undefined) facts.to = to;
	if (scaling) {
		facts.scaling = scaling;
		facts.scalingText = describeScaling(scaling);
		if (scaling.class === 'singleton') facts.singleton = singletonReason(scaling);
		if (to !== undefined) facts.outside = to < scaling.minReplicas || to > scaling.maxReplicas;
	}
	return facts;
}

/** The instances in the order a list shows them: the newest version first, then by id. */
export function sortInstances(instances: readonly Instance[]): Instance[] {
	return [...instances].sort(
		(a, b) => (b.version ?? 0) - (a.version ?? 0) || (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)
	);
}

export const INSTANCE_STATE_LABEL: Record<Instance['state'], string> = {
	starting: 'Starting',
	ready: 'Ready',
	unready: 'Not ready',
	unreachable: 'Unreachable',
	exited: 'Exited'
};
