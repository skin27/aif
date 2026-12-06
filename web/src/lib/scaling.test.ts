import { describe, expect, it } from 'vitest';
import type { ChangeRequest, Instance, Rollout, Scaling } from './api/types.ts';
import {
	boundsFieldOf,
	describeScaling,
	newest,
	progressLabel,
	progressSentence,
	rolloutOf,
	rolloutOutcome,
	rolloutProgress,
	scaleControl,
	scaleFacts,
	scaleKey,
	scalingOf,
	sortInstances,
	validateScaling,
	wantedOf
} from './scaling.ts';
import { summaryOf } from './testing.ts';

const OFF = { enabled: false, targetInFlight: 10, cooldownSeconds: 60 };
const SCALABLE: Scaling = { class: 'scalable', minReplicas: 1, maxReplicas: 5, autoscale: OFF };
const SINGLETON: Scaling = { class: 'singleton', reason: 'flow intake, source tick (timer)', minReplicas: 1, maxReplicas: 1, autoscale: OFF };

function instance(id: string, version: number, state: Instance['state'] = 'ready'): Instance {
	return { id, version, state, restarts: 0 };
}

function rollout(changes: Partial<Rollout> = {}): Rollout {
	return { fromVersion: 3, toVersion: 4, phase: 'progressing', startedAt: '2026-12-06T10:00:00Z', ...changes };
}

describe('the scaling of a summary', () => {
	it('is read when it is there, and absent for a Factory of slice 3', () => {
		expect(scalingOf(summaryOf('orders'))).toEqual(SCALABLE);
		const old = summaryOf('orders') as Partial<ReturnType<typeof summaryOf>>;
		delete old.scaling;
		expect(scalingOf(old)).toBeUndefined();
		expect(scalingOf(undefined)).toBeUndefined();
		expect(scalingOf({ scaling: { class: 'elastic', minReplicas: 1, maxReplicas: 2 } })).toBeUndefined();
		expect(scalingOf({ scaling: { class: 'scalable', minReplicas: '1', maxReplicas: 2 } })).toBeUndefined();
	});

	it('reads in words, a singleton with its reason', () => {
		expect(describeScaling(SCALABLE)).toBe('Scalable, 1 to 5 instances');
		expect(describeScaling({ ...SCALABLE, minReplicas: 2, maxReplicas: 2 })).toBe('Scalable, bounds 2 to 2: exactly 2 instances');
		expect(describeScaling(SINGLETON)).toBe('Singleton. It runs one instance only: flow intake, source tick (timer).');
		expect(describeScaling({ ...SINGLETON, reason: undefined })).toContain('fires or polls by itself');
	});
});

describe('the scale control', () => {
	it('is not shown without scaling', () => {
		expect(scaleControl(undefined, 3)).toEqual({ shown: false });
	});

	it('steps within the bounds, and not beyond them', () => {
		expect(scaleControl(SCALABLE, 3)).toEqual({ shown: true, value: 3, min: 1, max: 5, less: 2, more: 4 });
		expect(scaleControl(SCALABLE, 1)).toMatchObject({ less: undefined, more: 2 });
		expect(scaleControl(SCALABLE, 5)).toMatchObject({ less: 4, more: undefined });
		expect(scaleControl({ ...SCALABLE, minReplicas: 2, maxReplicas: 2 }, 2)).toMatchObject({ less: undefined, more: undefined });
	});

	it('steps back into bounds that changed under it', () => {
		expect(scaleControl({ ...SCALABLE, maxReplicas: 3 }, 5)).toMatchObject({ less: 3, more: undefined });
		expect(scaleControl({ ...SCALABLE, minReplicas: 3 }, 1)).toMatchObject({ less: undefined, more: 3 });
	});

	it('is disabled for a singleton, with the reason, and when the number is not known', () => {
		const singleton = scaleControl(SINGLETON, 1);
		expect(singleton).toMatchObject({ shown: true, value: 1, disabled: 'It runs one instance only: flow intake, source tick (timer).' });
		expect(singleton).not.toHaveProperty('more');
		const unknown = scaleControl(SCALABLE, undefined);
		expect(unknown).toMatchObject({ shown: true });
		expect(unknown.shown && unknown.value).toBeUndefined();
		expect(unknown.shown && unknown.disabled).toContain('does not say how many');
	});

	it('answers the keys of a spin button', () => {
		const state = scaleControl(SCALABLE, 3);
		expect(scaleKey(state, 'ArrowUp')).toBe(4);
		expect(scaleKey(state, 'ArrowRight')).toBe(4);
		expect(scaleKey(state, 'ArrowDown')).toBe(2);
		expect(scaleKey(state, 'Home')).toBe(1);
		expect(scaleKey(state, 'End')).toBe(5);
		expect(scaleKey(state, 'Enter')).toBeUndefined();
		expect(scaleKey(scaleControl(SCALABLE, 5), 'ArrowUp')).toBeUndefined();
		expect(scaleKey(scaleControl(SCALABLE, 5), 'End')).toBeUndefined();
		expect(scaleKey(scaleControl(SINGLETON, 1), 'ArrowUp')).toBeUndefined();
		expect(scaleKey(scaleControl(SCALABLE, undefined), 'Home')).toBeUndefined();
	});
});

describe('the progress of a rollout', () => {
	const replicas = (desired: number, ready = desired) => ({ desired, ready, wanted: desired });

	it('counts the rollout’s ready instances of the new version, of those that should run', () => {
		const progress = rolloutProgress(rollout({ updated: 2, ready: 1 }), replicas(3));

		expect(progress).toEqual({ from: 3, to: 4, done: 1, updated: 2, of: 3 });
		expect(progressLabel(progress!)).toBe('v3 → v4, 1 of 3');
		expect(progressSentence(progress!)).toBe('Rolling out from version 3 to version 4: 1 of 3 instances ready, 1 starting.');
		expect(progressSentence({ ...progress!, updated: 1 })).toBe('Rolling out from version 3 to version 4: 1 of 3 instances ready.');
	});

	it('says the versions alone when the Factory gives no counts', () => {
		const progress = rolloutProgress(rollout(), replicas(2));
		expect(progress).toEqual({ from: 3, to: 4, of: 2 });
		expect(progressLabel(progress!)).toBe('v3 → v4, rolling out');
	});

	it('never counts more than should run, nor fewer than one', () => {
		expect(rolloutProgress(rollout({ ready: 3, updated: 3 }), replicas(2, 3))?.done).toBe(2);
		expect(rolloutProgress(rollout({ fromVersion: undefined, ready: 0 }), undefined)).toEqual({ to: 4, done: 0, of: 1 });
		expect(progressLabel({ to: 4, done: 0, of: 1 })).toBe('v4, 0 of 1');
	});

	it('is nothing when no rollout is under way, or nothing should run', () => {
		expect(rolloutProgress(undefined, replicas(1))).toBeUndefined();
		expect(rolloutProgress(rollout({ phase: 'reverted' }), replicas(1))).toBeUndefined();
		expect(rolloutProgress(rollout({ phase: 'complete' }), replicas(1))).toBeUndefined();
		expect(rolloutProgress(rollout(), { desired: 0, ready: 0, wanted: 2 })).toBeUndefined();
	});
});

describe('the outcome of a rollout', () => {
	it('says which version went back to which, and why', () => {
		expect(rolloutOutcome(rollout({ phase: 'reverted', reason: 'not ready within 2m' }))).toBe(
			'v4 was reverted, back to v3: not ready within 2m'
		);
		expect(rolloutOutcome(rollout({ phase: 'failed', fromVersion: undefined, reason: 'exited' }))).toBe('v4 did not start: exited');
		expect(rolloutOutcome(rollout({ phase: 'reverted' }))).toBe('v4 was reverted, back to v3');
		expect(rolloutOutcome(rollout())).toBeUndefined();
		expect(rolloutOutcome(rollout({ phase: 'complete' }))).toBeUndefined();
		expect(rolloutOutcome(undefined)).toBeUndefined();
	});

	it('is said until another version is deployed', () => {
		expect(rolloutOutcome(rollout({ phase: 'reverted' }), 3)).toBe('v4 was reverted, back to v3');
		expect(rolloutOutcome(rollout({ phase: 'reverted' }), 5)).toBeUndefined();
		expect(rolloutOutcome(rollout({ phase: 'failed', fromVersion: undefined }), 4)).toBe('v4 did not start');
		expect(rolloutOutcome(rollout({ phase: 'failed', fromVersion: undefined }), 5)).toBeUndefined();
	});

	it('is read only when it has the shape of one', () => {
		expect(rolloutOf({ rollout: rollout() })).toEqual(rollout());
		expect(rolloutOf({ rollout: { phase: 'progressing' } })).toBeUndefined();
		expect(rolloutOf({})).toBeUndefined();
	});
});

describe('the number of instances wanted', () => {
	it('is replicas.wanted, running or stopped', () => {
		expect(wantedOf(summaryOf('a', { replicas: { desired: 3, ready: 2, wanted: 3 } }))).toBe(3);
		expect(
			wantedOf(summaryOf('a', { desiredState: 'stopped', state: 'stopped', replicas: { desired: 0, ready: 0, wanted: 4 } }))
		).toBe(4);
	});

	it('falls back, for a Factory of slice 3, to what runs, and is not known while stopped', () => {
		const old = (desiredState: 'running' | 'stopped', desired: number) =>
			({ desiredState, replicas: { desired, ready: desired } }) as unknown as Parameters<typeof wantedOf>[0];
		expect(wantedOf(old('running', 2))).toBe(2);
		expect(wantedOf(old('stopped', 0))).toBeUndefined();
		expect(wantedOf(undefined)).toBeUndefined();
	});
});

describe('the newest of two summaries', () => {
	it('is the one changed last, the first when both are as new', () => {
		const older = summaryOf('a', { updatedAt: '2026-12-06T10:00:00Z' });
		const newer = summaryOf('a', { updatedAt: '2026-12-06T10:00:01Z' });
		expect(newest(older, newer)).toBe(newer);
		expect(newest(newer, older)).toBe(newer);
		expect(newest(older, { ...older })).toBe(older);
		expect(newest(undefined, older)).toBe(older);
		expect(newest(older, undefined)).toBe(older);
	});
});

describe('the field of a refusal of the bounds', () => {
	it('is the one the Factory names; a singleton’s is the most', () => {
		expect(boundsFieldOf({ field: 'minReplicas' })).toBe('min');
		expect(boundsFieldOf({ field: 'maxReplicas' })).toBe('max');
		expect(boundsFieldOf({ code: 'singleton' })).toBe('max');
		expect(boundsFieldOf({ code: 'singleton', field: 'minReplicas' })).toBe('max');
		expect(boundsFieldOf({})).toBeUndefined();
	});
});

describe('the bounds form', () => {
	it('takes whole numbers from 1 to 100, the least not above the most', () => {
		expect(validateScaling('1', '5')).toEqual({ value: { minReplicas: 1, maxReplicas: 5 }, errors: {} });
		expect(validateScaling(' 2 ', '2')).toEqual({ value: { minReplicas: 2, maxReplicas: 2 }, errors: {} });
	});

	it('says what is wrong at the field', () => {
		expect(validateScaling('', '5').errors).toEqual({ min: 'The least is required.' });
		expect(validateScaling('1.5', '5').errors).toEqual({ min: 'The least is a whole number.' });
		expect(validateScaling('-1', '5').errors).toEqual({ min: 'The least is a whole number.' });
		expect(validateScaling('0', '5').errors).toEqual({ min: 'The least is from 1 to 100.' });
		expect(validateScaling('1', '101').errors).toEqual({ max: 'The most is from 1 to 100.' });
		expect(validateScaling('4', '2').errors).toEqual({ max: 'The most is at least the least (4).' });
		expect(validateScaling('x', '').errors).toEqual({ min: 'The least is a whole number.', max: 'The most is required.' });
		expect(validateScaling('4', '2').value).toBeUndefined();
	});

	it('leaves the singleton rule to the Factory, which knows the class', () => {
		expect(validateScaling('1', '3').value).toEqual({ minReplicas: 1, maxReplicas: 3 });
	});
});

describe('the facts of a scale proposal', () => {
	function change(review: Partial<ChangeRequest['review']>, replicas?: number): Pick<ChangeRequest, 'kind' | 'replicas' | 'review'> {
		return { kind: 'scale', replicas, review: { state: 'running', capabilities: [], capabilitiesAdded: [], ...review } };
	}

	it('are the replicas from and to and the scaling, as reviewed', () => {
		const facts = scaleFacts(change({ fromReplicas: 1, toReplicas: 3, scaling: SCALABLE }, 3));
		expect(facts).toEqual({ from: 1, to: 3, scaling: SCALABLE, scalingText: 'Scalable, 1 to 5 instances', outside: false });
	});

	it('say a singleton plainly', () => {
		const facts = scaleFacts(change({ fromReplicas: 1, toReplicas: 2, scaling: SINGLETON }, 2));
		expect(facts.singleton).toBe('It runs one instance only: flow intake, source tick (timer).');
		expect(facts.outside).toBe(true);
	});

	it('take the number of the change when the review has none, and say nothing of a scaling it lacks', () => {
		const facts = scaleFacts(change({}, 4));
		expect(facts).toEqual({ to: 4, outside: false });
	});
});

describe('the instances', () => {
	it('are listed newest version first, then by id', () => {
		const sorted = sortInstances([instance('b', 3), instance('c', 4), instance('a', 3), { id: 'z', state: 'ready', restarts: 0 }]);
		expect(sorted.map((one) => one.id)).toEqual(['c', 'a', 'b', 'z']);
	});
});
