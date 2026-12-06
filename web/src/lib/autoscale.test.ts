// The autoscale form and what the page says of autoscaling: pure functions
// of scaling.ts, and the fleet store turning autoscaling on again.

import { describe, expect, it, vi } from 'vitest';
import { ApiError, type Api } from './api/client.ts';
import type { Scaling } from './api/types.ts';
import {
	autoscaleOf,
	autoscaleOffLabel,
	autoscaleOffSentence,
	autoscaleStepLabel,
	autoscaleStepSentence,
	lastAutoscaleOf,
	scaleControl,
	validateAutoscale
} from './scaling.ts';
import { FleetStore } from './stores/fleet.svelte.ts';
import { fakeEventSources, summaryOf } from './testing.ts';

const ON = { enabled: true, targetInFlight: 10, cooldownSeconds: 60 };
const SCALING: Scaling = { class: 'scalable', minReplicas: 1, maxReplicas: 5, autoscale: ON };
// formatClock shows local time: the times are made in it, so the test holds in any zone.
const AT = new Date(2026, 11, 6, 10, 15, 30).toISOString();

describe('the autoscale form', () => {
	it('takes a target of 1 to 10000 and a cooldown of 30 to 3600 seconds', () => {
		expect(validateAutoscale('10', '60')).toEqual({ value: { targetInFlight: 10, cooldownSeconds: 60 }, errors: {} });
		expect(validateAutoscale('0', '60').errors.target).toBe('The target is from 1 to 10000.');
		expect(validateAutoscale('10001', '60').errors.target).toBeDefined();
		expect(validateAutoscale('10', '29').errors.cooldown).toBe('The cooldown is from 30 to 3600.');
		expect(validateAutoscale('', 'x')).toEqual({ errors: { target: 'The target is required.', cooldown: 'The cooldown is a whole number.' } });
	});
});

describe('what the page says of autoscaling', () => {
	it('reads it from the scaling, and nothing from a Factory that sends none', () => {
		expect(autoscaleOf(SCALING)).toEqual(ON);
		expect(autoscaleOf({ class: 'scalable', minReplicas: 1, maxReplicas: 5 } as Scaling)).toBeUndefined();
		expect(lastAutoscaleOf(SCALING)).toBeUndefined();
	});

	it('names the last step and its reason', () => {
		const step = { at: AT, from: 2, to: 4, reason: 'in flight 35 over 2 ready instances, target 10' };
		expect(lastAutoscaleOf({ ...SCALING, lastAutoscale: step })).toEqual(step);
		expect(autoscaleStepLabel(step)).toBe('2 → 4 at 10:15:30');
		expect(autoscaleStepSentence(step)).toBe('The autoscaler scaled up from 2 to 4 at 10:15:30: in flight 35 over 2 ready instances, target 10.');
	});

	it('says why it is off when the Factory turned it off: a person who scaled, or a singleton', () => {
		const byAnn = { at: AT, cause: 'scale' as const, by: { id: 'ann', name: 'Ann' } };
		expect(autoscaleOffSentence(byAnn)).toBe('Autoscaling was turned off at 10:15:30 because Ann scaled it by hand; the number they chose stays.');
		expect(autoscaleOffLabel(byAnn)).toBe('Autoscale off: scaled by Ann');
		expect(autoscaleOffSentence({ at: AT, cause: 'singleton' })).toContain('a deployed version made the integration a singleton');
	});

	it('a scale control the roles do not allow is shown, disabled, with why', () => {
		const control = scaleControl(SCALING, 2, 'Scaling needs the role operator; your highest role is viewer.');
		expect(control).toMatchObject({ shown: true, value: 2, disabled: 'Scaling needs the role operator; your highest role is viewer.' });
		expect(control.shown && control.more).toBeUndefined();
	});
});

describe('turning autoscaling on again from the tile', () => {
	function fleetWith(setScaling: Api['setScaling']) {
		const streams = fakeEventSources();
		const fleet = new FleetStore({ api: { play: vi.fn(), stop: vi.fn(), setScaling }, eventSource: streams.open });
		fleet.connect();
		const off = {
			...SCALING,
			minReplicas: 2,
			autoscale: { enabled: false, targetInFlight: 20, cooldownSeconds: 90, disabled: { at: AT, cause: 'scale' as const, by: { id: 'ann', name: 'Ann' } } }
		};
		streams.latest.emit('fleet.snapshot', { at: AT, integrations: [summaryOf('pricing', { scaling: off })] });
		return fleet;
	}

	it('puts the bounds it has and the settings it had, enabled', async () => {
		const setScaling = vi.fn(async () => summaryOf('pricing', { scaling: { ...SCALING, minReplicas: 2 }, updatedAt: '2026-12-05T12:00:05Z' }));
		const fleet = fleetWith(setScaling);
		await fleet.resumeAutoscale('pricing');
		expect(setScaling).toHaveBeenCalledWith('pricing', {
			minReplicas: 2,
			maxReplicas: 5,
			autoscale: { enabled: true, targetInFlight: 20, cooldownSeconds: 90 }
		});
		expect(fleet.get('pricing')?.scaling.autoscale.enabled).toBe(true);
		fleet.disconnect();
	});

	it('keeps a refusal for the tile', async () => {
		const setScaling = vi.fn(async (): Promise<ReturnType<typeof summaryOf>> => {
			throw new ApiError({ title: 'Conflict', status: 409, code: 'singleton' });
		});
		const fleet = fleetWith(setScaling);
		await fleet.resumeAutoscale('pricing');
		expect(fleet.autoscaleProblem('pricing')).toMatchObject({ code: 'singleton' });
		expect(fleet.resumingAutoscale('pricing')).toBe(false);
		fleet.disconnect();
	});
});
