import { describe, expect, it } from 'vitest';
import { failedOrder, reviewedOrder } from './fixtures.ts';
import { formatDuration } from './list.ts';
import { flowLinkKey, flowPath, litSentence, pathTransitions, stepPath, stepTransitions, takenFlowLinks, takenStepLinks, transitionLabel } from './path.ts';

describe('the path of an execution', () => {
	it('keeps the execution and those linked by parent, upstream and downstream, but not its replays', () => {
		const trace = failedOrder();
		const path = pathTransitions(trace);
		expect(path.map((transition) => transition.state)).not.toContain('s20');
		// fulfil's own (with price, called inside it) and intake's, which it came from.
		expect(path).toHaveLength(11);
	});

	it('for a replay: the replay and what it reached, not the original it came from', () => {
		const path = pathTransitions({ ...failedOrder(), exec: 's20' });
		expect(path.map((transition) => transition.state)).toEqual(['s20', 's21', 's22']);
	});

	it('from upstream: the executions its message reached, not the ones it did not', () => {
		const order = reviewedOrder();
		expect(pathTransitions(order)).toHaveLength(16);
		// Selected in review: intake upstream, fulfil downstream.
		expect(new Set(pathTransitions({ ...order, exec: 'r7' }).map((transition) => transition.flow))).toEqual(new Set(['intake', 'review', 'fulfil', 'price']));
	});

	it('names the links it took, not every link between lit nodes', () => {
		const order = reviewedOrder();
		const links = [
			{ from: 'intake', step: 'to-review', to: 'review' },
			{ from: 'intake', step: 'to-fulfil', to: 'fulfil' },
			{ from: 'review', step: 'to-fulfil', to: 'fulfil' },
			{ from: 'fulfil', step: 'ask-price', to: 'price' }
		];
		// intake and fulfil are both lit, but the order went through review: intake -> fulfil stays dark.
		expect([...takenFlowLinks(order.transitions, links)].sort()).toEqual([
			flowLinkKey('fulfil', 'ask-price', 'price'),
			flowLinkKey('intake', 'to-review', 'review'),
			flowLinkKey('review', 'to-fulfil', 'fulfil')
		]);
		const steps = [
			{ id: 'tick', links: [{ target: 'amount' }] },
			{ id: 'amount', links: [{ target: 'make-order' }] },
			{ id: 'make-order', links: [{ target: 'by-amount' }] },
			{ id: 'by-amount', links: [{ target: 'to-review' }, { target: 'to-fulfil' }] },
			{ id: 'to-review', links: [] },
			{ id: 'to-fulfil', links: [] }
		];
		expect([...takenStepLinks(order.transitions, 'intake', steps)]).toEqual([
			'tick->amount#0',
			'amount->make-order#0',
			'make-order->by-amount#0',
			'by-amount->to-review#0'
		]);
	});

	it('on the integration canvas lights the flows it went through, each with its time and how it ended', () => {
		const flows = flowPath(pathTransitions(failedOrder()));
		expect([...flows.keys()].sort()).toEqual(['fulfil', 'intake', 'price']);
		expect(flows.has('review')).toBe(false);

		const intake = flows.get('intake')!;
		expect(intake.outcome).toBe('ok');
		expect(intake.time).toBe('2026-12-06T10:00:00.000Z');
		// From its first start to its last end.
		expect(intake.durationMs).toBe(6);

		const fulfil = flows.get('fulfil')!;
		expect(fulfil.outcome).toBe('failed');
		expect(fulfil.error).toBe('flowlink price: step total: jq: "seventy" is not a number');
		expect(flows.get('price')!.outcome).toBe('failed');
	});

	it('on a flow canvas lights the steps, a failed one marked with its error', () => {
		const path = pathTransitions(failedOrder());
		const steps = stepPath(path, 'fulfil');
		expect([...steps.keys()]).toEqual(['next', 'ask-price']);
		expect(steps.has('done')).toBe(false);
		const ask = steps.get('ask-price')!;
		expect(ask).toMatchObject({ outcome: 'failed', status: 'failed', durationMs: 5, state: 's10', transitions: 1 });
		expect(ask.error).toContain('is not a number');
		expect(steps.get('next')).toMatchObject({ outcome: 'passed', status: 'received', state: 's7' });

		const intake = stepPath(path, 'intake');
		expect(intake.get('by-amount')).toMatchObject({ outcome: 'ok', status: 'routed' });
		expect(intake.get('make-order')).toMatchObject({ outcome: 'ok', durationMs: 2, time: '2026-12-06T10:00:00.002Z' });
		// The exchange's own transitions name no step.
		expect([...intake.keys()]).not.toContain(undefined);
	});

	it('lights a replay alone when it is the execution selected', () => {
		const steps = stepPath(pathTransitions({ ...failedOrder(), exec: 's20' }), 'fulfil');
		const ask = steps.get('ask-price')!;
		expect(ask.states).toEqual(['s20', 's21']);
		expect(ask.outcome).toBe('ok');
		expect(steps.get('done')).toMatchObject({ outcome: 'ok' });
		expect(steps.has('next')).toBe(false);
	});

	it('gives the transitions of a step in log order, and words for each', () => {
		expect(stepTransitions(failedOrder().transitions, 'fulfil', 'ask-price').map((transition) => transition.state)).toEqual(['s10', 's20', 's21']);
		expect(transitionLabel('exchange.failed')).toBe('Ended: failed');
		expect(transitionLabel('something-new')).toBe('something-new');
		const steps = stepPath(pathTransitions(failedOrder()), 'fulfil');
		expect(litSentence(steps.get('ask-price')!, formatDuration)).toBe('failed after 5 ms: flowlink price: step total: jq: "seventy" is not a number');
		expect(litSentence(stepPath(pathTransitions(failedOrder()), 'intake').get('amount')!, formatDuration)).toBe('completed in 1 ms');
	});
});
