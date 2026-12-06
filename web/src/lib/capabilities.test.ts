import { describe, expect, it, vi } from 'vitest';
import { ApiError } from './api/client.ts';
import type { Capability } from './api/types.ts';
import { markUngrantable, ungrantableList, ungrantableOf, ungrantableWarning } from './capabilities.ts';
import { FleetStore } from './stores/fleet.svelte.ts';
import { fakeEventSources, summaryOf } from './testing.ts';

const LOG: Capability = { flow: 'fulfil', step: 'done', kind: 'fs.write', target: '/var/log/orders.log' };
const ANY_HOST: Capability = { flow: 'fulfil', step: 'post', kind: 'net.connect', target: '${host}:443' };

describe('capabilities', () => {
	it('are marked when the sandbox cannot grant them', () => {
		expect(markUngrantable([LOG, ANY_HOST], [ANY_HOST])).toEqual([
			{ capability: LOG, ungrantable: false },
			{ capability: ANY_HOST, ungrantable: true }
		]);
		// One that is ungrantable is listed even when the list left it out.
		expect(markUngrantable([], [ANY_HOST])).toEqual([{ capability: ANY_HOST, ungrantable: true }]);
	});

	it('say in a sentence what a version or a draft cannot do', () => {
		expect(ungrantableList([ANY_HOST, { ...ANY_HOST, step: 'other' }])).toBe('net.connect ${host}:443');
		expect(ungrantableWarning(4, [ANY_HOST])).toBe(
			'Version 4 needs a capability the sandbox cannot grant: net.connect ${host}:443. The Factory refuses to deploy or play it until it is gone.'
		);
		expect(ungrantableWarning('draft', [ANY_HOST])).toContain('Its version can be saved, but not deployed or played');
	});

	it('of a 422 ungrantable are read from the problem, and only from that one', () => {
		expect(ungrantableOf({ code: 'ungrantable', capabilities: [ANY_HOST] })).toEqual([ANY_HOST]);
		expect(ungrantableOf({ code: 'invalid-document' })).toBeUndefined();
		expect(ungrantableOf(undefined)).toBeUndefined();
	});
});

describe('Play of a version the sandbox cannot grant', () => {
	function fleetWith(ungrantable: (id: string, version: number) => Promise<Capability[] | undefined>) {
		const play = vi.fn(async () => undefined);
		const stop = vi.fn(async () => undefined);
		const streams = fakeEventSources();
		const fleet = new FleetStore({ api: { play, stop }, eventSource: streams.open, ungrantable });
		fleet.connect();
		streams.latest.emit('fleet.snapshot', {
			at: '2026-12-06T10:00:00Z',
			integrations: [summaryOf('invoices', { desiredState: 'stopped', state: 'stopped', version: 4 })]
		});
		return { fleet, play };
	}

	it('is not tried: the tile warns first, naming what cannot be granted; Play anyway tries', async () => {
		const ungrantable = vi.fn(async () => [ANY_HOST]);
		const { fleet, play } = fleetWith(ungrantable);

		await fleet.play('invoices');
		expect(ungrantable).toHaveBeenCalledWith('invoices', 4);
		expect(play).not.toHaveBeenCalled();
		expect(fleet.warning('invoices')).toEqual({ version: 4, capabilities: [ANY_HOST] });

		await fleet.play('invoices', { anyway: true });
		expect(play).toHaveBeenCalledOnce();
		expect(fleet.warning('invoices')).toBeUndefined();
		fleet.disconnect();
	});

	it('asks once per version: a version never changes', async () => {
		const ungrantable = vi.fn(async () => [ANY_HOST]);
		const { fleet } = fleetWith(ungrantable);
		await fleet.play('invoices');
		fleet.dismissWarning('invoices');
		await fleet.play('invoices');
		expect(ungrantable).toHaveBeenCalledOnce();
		expect(fleet.warning('invoices')).toBeDefined();
		fleet.disconnect();
	});

	it('a version that can be granted, or one that cannot be read, is played at once', async () => {
		const granted = fleetWith(vi.fn(async () => []));
		await granted.fleet.play('invoices');
		expect(granted.play).toHaveBeenCalledOnce();
		granted.fleet.disconnect();

		const unknown = fleetWith(vi.fn(async () => Promise.reject(new Error('503'))));
		await unknown.fleet.play('invoices');
		expect(unknown.play).toHaveBeenCalledOnce();
		unknown.fleet.disconnect();
	});

	it('refused all the same with 422: the problem keeps the capabilities', async () => {
		const play = vi.fn(async () => {
			throw new ApiError({ title: 'Unprocessable', status: 422, code: 'ungrantable', detail: 'needs net.connect ${host}:443', capabilities: [ANY_HOST] });
		});
		const streams = fakeEventSources();
		const fleet = new FleetStore({ api: { play, stop: vi.fn() }, eventSource: streams.open });
		fleet.connect();
		streams.latest.emit('fleet.snapshot', { at: '2026-12-06T10:00:00Z', integrations: [summaryOf('invoices', { desiredState: 'stopped', state: 'stopped' })] });
		await fleet.play('invoices');
		expect(fleet.problem('invoices')).toMatchObject({ command: 'play', code: 'ungrantable', capabilities: [ANY_HOST] });
		fleet.disconnect();
	});
});
