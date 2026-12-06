import { describe, expect, it } from 'vitest';
import { chatContext } from './context.ts';

const none = { query: '', states: [] };

describe('the context sent with a message', () => {
	it('on the main view: the route, and the filter when one is set', () => {
		expect(chatContext({ pathname: '/', search: '' }, none)).toEqual({ route: '/' });
		expect(chatContext({ pathname: '/', search: '?q=ord&state=failed' }, { query: ' ord ', states: ['failed', 'degraded'] })).toEqual({
			route: '/',
			filter: { query: 'ord', states: ['failed', 'degraded'] }
		});
		expect(chatContext({ pathname: '/', search: '' }, { query: '', states: ['failed'] })).toEqual({
			route: '/',
			filter: { states: ['failed'] }
		});
	});

	it('on the integration canvas: the integration, and the flow selected', () => {
		expect(chatContext({ pathname: '/i/orders', search: '' }, none)).toEqual({ route: '/i/orders', integration: 'orders' });
		expect(chatContext({ pathname: '/i/orders', search: '?select=intake&tab=stats' }, none)).toEqual({
			route: '/i/orders',
			integration: 'orders',
			flow: 'intake'
		});
	});

	it('on a flow canvas: the flow, and the step selected', () => {
		expect(chatContext({ pathname: '/i/orders/f/intake', search: '?step=tick' }, none)).toEqual({
			route: '/i/orders/f/intake',
			integration: 'orders',
			flow: 'intake',
			step: 'tick'
		});
		// `select` means nothing on a flow canvas.
		expect(chatContext({ pathname: '/i/orders/f/intake', search: '?select=other' }, none)).toEqual({
			route: '/i/orders/f/intake',
			integration: 'orders',
			flow: 'intake'
		});
	});

	it('decodes the segments of the path, and keeps the filter on a canvas too', () => {
		expect(chatContext({ pathname: '/i/a%20b/f/c%2Fd', search: '' }, { query: 'x', states: [] })).toEqual({
			route: '/i/a%20b/f/c%2Fd',
			integration: 'a b',
			flow: 'c/d',
			filter: { query: 'x' }
		});
	});
});
