import { describe, expect, it } from 'vitest';
import { parseInline, parseMarkdown, plainText, safeHref, type Block, type Inline } from './markdown.ts';

const text = (value: string): Inline => ({ type: 'text', text: value });

/** Every href in a tree, at any depth. */
function hrefs(blocks: Block[]): string[] {
	const found: string[] = [];
	const walk = (nodes: Inline[]) => {
		for (const node of nodes) {
			if (node.type === 'link') found.push(node.href);
			if (node.type === 'em' || node.type === 'strong' || node.type === 'link') walk(node.children);
		}
	};
	for (const block of blocks) {
		if (block.type === 'paragraph' || block.type === 'heading') walk(block.children);
		if (block.type === 'list') block.items.forEach(walk);
	}
	return found;
}

describe('the blocks', () => {
	it('paragraphs are split by blank lines; a line break inside one is kept', () => {
		expect(parseMarkdown('one\ntwo\n\nthree')).toEqual([
			{ type: 'paragraph', children: [text('one\ntwo')] },
			{ type: 'paragraph', children: [text('three')] }
		]);
	});

	it('a fenced code block keeps its text as it is, with its language', () => {
		expect(parseMarkdown('Look:\n```dil\nflow a {\n  *not* emphasis <b>\n}\n```\nafter')).toEqual([
			{ type: 'paragraph', children: [text('Look:')] },
			{ type: 'code', info: 'dil', text: 'flow a {\n  *not* emphasis <b>\n}' },
			{ type: 'paragraph', children: [text('after')] }
		]);
		expect(parseMarkdown('~~~\nx\n~~~')).toEqual([{ type: 'code', info: '', text: 'x' }]);
	});

	it('an unclosed fence runs to the end, as text', () => {
		expect(parseMarkdown('```\n<script>alert(1)</script>\n[x](javascript:alert(1))')).toEqual([
			{ type: 'code', info: '', text: '<script>alert(1)</script>\n[x](javascript:alert(1))' }
		]);
	});

	it('a fence is closed only by the same character, at least as long', () => {
		expect(parseMarkdown('````\n```\n~~~~\n````')).toEqual([{ type: 'code', info: '', text: '```\n~~~~' }]);
	});

	it('lists, ordered and not, with continuation lines and blank lines between items', () => {
		expect(parseMarkdown('- one\n- **two**\n  more\n\n- three\n\n3. a\n4) b')).toEqual([
			{
				type: 'list',
				ordered: false,
				start: 1,
				items: [[text('one')], [{ type: 'strong', children: [text('two')] }, text('\nmore')], [text('three')]]
			},
			{ type: 'list', ordered: true, start: 3, items: [[text('a')], [text('b')]] }
		]);
	});

	it('a heading line is a strong paragraph', () => {
		expect(parseMarkdown('## Why it fails ##')).toEqual([{ type: 'heading', children: [text('Why it fails')] }]);
	});

	it('takes CRLF line endings', () => {
		expect(parseMarkdown('a\r\n\r\nb')).toHaveLength(2);
	});
});

describe('the inlines', () => {
	it('emphasis, strong, both, and inline code', () => {
		expect(parseInline('*a* _b_ **c** __d__ ***e*** `f`')).toEqual([
			{ type: 'em', children: [text('a')] },
			text(' '),
			{ type: 'em', children: [text('b')] },
			text(' '),
			{ type: 'strong', children: [text('c')] },
			text(' '),
			{ type: 'strong', children: [text('d')] },
			text(' '),
			{ type: 'strong', children: [{ type: 'em', children: [text('e')] }] },
			text(' '),
			{ type: 'code', text: 'f' }
		]);
	});

	it('nested emphasis', () => {
		expect(parseInline('**a *b* c**')).toEqual([
			{ type: 'strong', children: [text('a '), { type: 'em', children: [text('b')] }, text(' c')] }
		]);
		expect(parseInline('*a **b***')).toEqual([
			{ type: 'em', children: [text('a '), { type: 'strong', children: [text('b')] }] }
		]);
	});

	it('an underscore inside a word is a character: tool names stay whole', () => {
		expect(parseInline('fleet_list and errors_list')).toEqual([text('fleet_list and errors_list')]);
	});

	it('unmatched or spaced delimiters are text', () => {
		expect(parseInline('a * b * c')).toEqual([text('a * b * c')]);
		expect(parseInline('**open')).toEqual([text('**open')]);
		expect(parseInline('`open')).toEqual([text('`open')]);
		expect(parseInline('****')).toEqual([text('****')]);
	});

	it('code keeps what is inside it as text, and a run of backticks fits a backtick', () => {
		expect(parseInline('`*x* <b>`')).toEqual([{ type: 'code', text: '*x* <b>' }]);
		expect(parseInline('`` a`b ``')).toEqual([{ type: 'code', text: 'a`b' }]);
	});

	it('a backslash escapes punctuation', () => {
		expect(parseInline('\\*not\\* \\[x](y)')).toEqual([text('*not* [x](y)')]);
	});

	it('links to http, https and a path of the app', () => {
		expect(parseInline('[docs](https://example.com/a_(b)) and [orders](/i/orders?step=tick)')).toEqual([
			{ type: 'link', href: 'https://example.com/a_(b)', external: true, children: [text('docs')] },
			text(' and '),
			{ type: 'link', href: '/i/orders?step=tick', external: false, children: [text('orders')] }
		]);
	});

	it('link text may carry emphasis and code, never brackets, so never another link', () => {
		expect(parseInline('[**a** `b`](/e)')).toEqual([
			{
				type: 'link',
				href: '/e',
				external: false,
				children: [{ type: 'strong', children: [text('a')] }, text(' '), { type: 'code', text: 'b' }]
			}
		]);
		expect(parseInline('[x [c](/d)](/e)')).toEqual([
			text('[x '),
			{ type: 'link', href: '/d', external: false, children: [text('c')] },
			text('](/e)')
		]);
	});

	it('a target with white space is no link', () => {
		expect(parseInline('[x](/a b)')).toEqual([text('[x](/a b)')]);
	});
});

describe('hostile input', () => {
	it('raw HTML is text, wherever it is', () => {
		const blocks = parseMarkdown('<script>alert(1)</script>\n\n<img src=x onerror="alert(1)">\n\n- <b>x</b>\n\n**<i>y</i>**');
		expect(blocks).toEqual([
			{ type: 'paragraph', children: [text('<script>alert(1)</script>')] },
			{ type: 'paragraph', children: [text('<img src=x onerror="alert(1)">')] },
			{ type: 'list', ordered: false, start: 1, items: [[text('<b>x</b>')]] },
			{ type: 'paragraph', children: [{ type: 'strong', children: [text('<i>y</i>')] }] }
		]);
	});

	it('a link to javascript:, data:, vbscript: or another host in disguise is shown as written', () => {
		for (const target of [
			'javascript:alert(1)',
			'JaVaScRiPt:alert(1)',
			' javascript:alert(1)',
			'java\tscript:alert(1)',
			'data:text/html;base64,PHNjcmlwdD4=',
			'vbscript:msgbox',
			'//evil.example',
			'/\\evil.example',
			'http:/evil',
			'https://',
			'mailto:a@b.c',
			'#top',
			'relative/path'
		]) {
			const source = `[click](${target})`;
			const blocks = parseMarkdown(source);
			expect(hrefs(blocks), target).toEqual([]);
		}
		expect(parseInline('[click](javascript:alert(1))')).toEqual([text('[click](javascript:alert(1))')]);
	});

	it('safeHref takes only http, https and app paths', () => {
		expect(safeHref('https://example.com')).toEqual({ href: 'https://example.com', external: true });
		expect(safeHref('HTTP://example.com')).toEqual({ href: 'HTTP://example.com', external: true });
		expect(safeHref('/i/orders')).toEqual({ href: '/i/orders', external: false });
		expect(safeHref('/i/orders\nx')).toBeUndefined();
		expect(safeHref('https://example.com/\u0000')).toBeUndefined();
	});

	it('deeply nested emphasis ends in text, not in a stack overflow', () => {
		const deep = '*a '.repeat(500) + 'x' + ' a*'.repeat(500);
		const blocks = parseMarkdown(deep);
		expect(blocks).toHaveLength(1);
		let depth = 0;
		let node: Inline | undefined = blocks[0]?.type === 'paragraph' ? blocks[0].children[0] : undefined;
		while (node?.type === 'em') {
			depth++;
			node = node.children.find((child) => child.type === 'em') ?? node.children[0];
		}
		expect(depth).toBeLessThanOrEqual(7);
	});

	it('long runs of delimiters and brackets are quick', () => {
		const started = performance.now();
		parseMarkdown('*'.repeat(20_000));
		parseMarkdown('_a'.repeat(10_000));
		parseMarkdown('['.repeat(20_000) + ']('.repeat(5000));
		parseMarkdown('`'.repeat(5000) + 'x');
		expect(performance.now() - started).toBeLessThan(3000);
	});

	// An error text full of delimiters, quoted by the assistant, must not
	// freeze the page: each of these was seconds to minutes when the parse
	// was quadratic. The time is for one parse of 60,000 characters, of which
	// MARKDOWN_LIMIT get Markdown treatment; the inline pass itself is timed
	// over the whole length too.
	const HOSTILE = {
		'*a ': '*a ',
		'_a ': '_a ',
		'**a ': '**a ',
		'*a _b ': '*a _b ',
		'nested': '*a _b *c _d *e _f ',
		'mixed': '*a `b ** _c [',
		'brackets': '[a',
		'links': '[a](b ',
		'backticks': ' ``a',
		'heading spaces': '# ' + ' '.repeat(10) + 'x',
		'escapes': '\\*'
	};
	for (const [name, unit] of Object.entries(HOSTILE)) {
		it(`60,000 characters of ${JSON.stringify(name)} parse in well under a second`, () => {
			const source = unit.repeat(Math.ceil(60_000 / unit.length)).slice(0, 60_000);
			const started = performance.now();
			parseMarkdown(source);
			plainText(source);
			parseInline(source);
			expect(performance.now() - started).toBeLessThan(1000);
		});
	}

	it('a heading line of white space is quick', () => {
		const started = performance.now();
		parseMarkdown('# ' + ' \t'.repeat(20_000) + 'x');
		expect(performance.now() - started).toBeLessThan(500);
	});

	it('beyond the limit a message is plain text, cut at a line break', () => {
		const head = 'line *one*\n'.repeat(1800);
		const blocks = parseMarkdown(head + '*tail* <b>x</b>\n'.repeat(400));
		const last = blocks.at(-1);
		expect(last?.type).toBe('plain');
		expect(last?.type === 'plain' && last.text.startsWith('*tail* <b>x</b>')).toBe(true);
		expect(blocks[0]).toEqual({ type: 'paragraph', children: expect.arrayContaining([{ type: 'em', children: [text('one')] }]) });
	});

	it('zero-width and direction characters make no link', () => {
		for (const target of ['/​/evil.example', 'https://evil.example/‮', '/﻿/x']) {
			expect(safeHref(target), JSON.stringify(target)).toBeUndefined();
		}
	});

	it('the plain text of a message has no marks', () => {
		expect(plainText('**Two** integrations fail:\n\n- `edi-inbound`\n- [ledger](/i/ledger-sync)')).toBe(
			'Two integrations fail:\nedi-inbound\nledger'
		);
	});
});
