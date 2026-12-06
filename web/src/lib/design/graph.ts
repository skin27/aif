// The graph of a version or a draft, turned into what the two canvases draw:
// plain nodes and edges in the shape Svelte Flow takes. Pure functions, so
// that they are tested without a browser. Positions are left at zero; the
// layout (ELK, in a worker) sets them, and the routes of the edges. An edge
// carries the text of its label as `label`, so that the layout makes room
// for it; the edge components draw it.

import type { Edge, Node } from '@xyflow/svelte';
import type {
	Changes,
	Counters,
	Diagnostic,
	FlowNode,
	FlowSummary,
	Graph,
	StepKind,
	StepLink,
	StepNode
} from '../api/types.ts';
import { formatDuration } from '../trace/list.ts';
import { flowLinkKey, litSentence, type LitNode } from '../trace/path.ts';
import type { Route } from './layout.ts';

/** How a node differs from the base version of a draft. */
export type ChangeMark = 'added' | 'changed';

export interface DiagnosticCount {
	errors: number;
	warnings: number;
}

export interface FlowNodeData extends Record<string, unknown> {
	flow: FlowNode;
	/** Live counts of the flow, when a runtime ever reported it. */
	counters?: Counters;
	diagnostics: DiagnosticCount;
	change?: ChangeMark;
	/** In Trace mode: whether the path of an execution is shown, and how it went through this flow. */
	tracing?: boolean;
	lit?: LitNode;
}

export interface StepNodeData extends Record<string, unknown> {
	flowId: string;
	step: StepNode;
	diagnostics: DiagnosticCount;
	change?: ChangeMark;
	/** For a changed step: the names of the options that changed. */
	changedOptions?: string[];
	/** In Trace mode: whether the path of an execution is shown, and how it went through this step. */
	tracing?: boolean;
	lit?: LitNode;
}

export type EdgeKind = StepLink['kind'];

export interface StepEdgeData extends Record<string, unknown> {
	kind: EdgeKind;
	/** The rule of a branch: `when`, `otherwise`, ... */
	rule?: string;
	/** The condition of a branch as written, for the hover. */
	condition?: string;
	/** A short form of the condition, for the label. */
	short?: string;
	/** Where the layout routed the edge. */
	route?: Route;
	/** In Trace mode: the execution took this link (a transition came along it). */
	lit?: boolean;
}

export interface FlowEdgeData extends Record<string, unknown> {
	/** How the message travels, as DIF names it: `queue`, `flowlink`, ... */
	kind: string;
	/** The URI of the step that sends, such as `queue:review`. */
	uri: string;
	/** The id of the step that sends. */
	step: string;
	route?: Route;
	lit?: boolean;
}

export type FlowCanvasNode = Node<FlowNodeData, 'flow'>;
export type StepCanvasNode = Node<StepNodeData, 'step'>;
export type FlowCanvasEdge = Edge<FlowEdgeData, 'flowlink'>;
export type StepCanvasEdge = Edge<StepEdgeData, 'steplink'>;

/** The size every node of a canvas has: the layout needs it before anything is drawn. */
export const NODE_SIZE = {
	flow: { width: 224, height: 120 },
	step: { width: 200, height: 84 },
	// In Trace mode a node also says how the execution went there, and a failed one its error.
	flowTrace: { width: 224, height: 156 },
	stepTrace: { width: 220, height: 128 }
} as const;

/** The head of every edge: it says which way messages go. */
const ARROW = { type: 'arrowclosed', width: 16, height: 16 } as const;

const NO_DIAGNOSTICS: DiagnosticCount = { errors: 0, warnings: 0 };

function count(diagnostics: readonly Diagnostic[]): DiagnosticCount {
	if (diagnostics.length === 0) return NO_DIAGNOSTICS;
	let errors = 0;
	let warnings = 0;
	for (const diagnostic of diagnostics) {
		if (diagnostic.severity === 'error') errors += 1;
		else warnings += 1;
	}
	return { errors, warnings };
}

/** The diagnostics of one flow, or of one step of it. */
export function diagnosticsOf(
	diagnostics: readonly Diagnostic[],
	flow: string,
	step?: string
): Diagnostic[] {
	return diagnostics.filter(
		(diagnostic) => diagnostic.flow === flow && (step === undefined || diagnostic.step === step)
	);
}

/** The words for a count of diagnostics: `2 errors, 1 warning`, or empty for none. */
export function describeDiagnostics({ errors, warnings }: DiagnosticCount): string {
	const parts: string[] = [];
	if (errors > 0) parts.push(`${errors} ${errors === 1 ? 'error' : 'errors'}`);
	if (warnings > 0) parts.push(`${warnings} ${warnings === 1 ? 'warning' : 'warnings'}`);
	return parts.join(', ');
}

/** At most `max` characters of a condition, on one line. */
export function shorten(text: string, max = 28): string {
	const line = text.replace(/\s+/g, ' ').trim();
	return line.length <= max ? line : `${line.slice(0, max - 1).trimEnd()}…`;
}

export const STEP_KIND_LABEL: Record<StepKind, string> = {
	source: 'Source',
	action: 'Action',
	router: 'Router',
	sink: 'Sink',
	error: 'Error handler'
};

function flowMark(changes: Changes | undefined, flow: string): ChangeMark | undefined {
	if (!changes) return undefined;
	if (changes.flowsAdded.includes(flow)) return 'added';
	if (changes.flowsChanged.includes(flow)) return 'changed';
	return undefined;
}

export interface IntegrationCanvasInput {
	graph: Graph;
	/** The live summaries of the flows, from the integration's detail. */
	flows?: readonly FlowSummary[];
	diagnostics?: readonly Diagnostic[];
	changes?: Changes;
	/** The id of the selected flow. */
	selected?: string;
	/** In Trace mode: the flows the selected execution went through (empty when none is selected). */
	lit?: ReadonlyMap<string, LitNode>;
	/** In Trace mode: the message paths the execution took, by `flowLinkKey`. */
	taken?: ReadonlySet<string>;
}

/** The integration canvas: one node per flow, one edge per message path between flows. */
export function integrationCanvas({
	graph,
	flows = [],
	diagnostics = [],
	changes,
	selected,
	lit,
	taken
}: IntegrationCanvasInput): { nodes: FlowCanvasNode[]; edges: FlowCanvasEdge[] } {
	const live = new Map(flows.map((flow) => [flow.id, flow]));
	const ids = new Set(graph.flows.map((flow) => flow.id));

	const nodes = graph.flows.map((flow): FlowCanvasNode => {
		const data: FlowNodeData = {
			flow,
			diagnostics: count(diagnosticsOf(diagnostics, flow.id)),
			counters: live.get(flow.id)?.counters
		};
		const change = flowMark(changes, flow.id);
		if (change) data.change = change;
		if (lit && lit.size > 0) {
			data.tracing = true;
			const node = lit.get(flow.id);
			if (node) data.lit = node;
		}
		return {
			id: flow.id,
			type: 'flow',
			position: { x: 0, y: 0 },
			...(lit ? NODE_SIZE.flowTrace : NODE_SIZE.flow),
			data,
			selected: flow.id === selected,
			draggable: false,
			connectable: false,
			deletable: false,
			ariaLabel: flowLabel(data)
		};
	});

	const edges = graph.links
		.filter((link) => ids.has(link.from) && ids.has(link.to))
		.map((link, index): FlowCanvasEdge => {
			const sender = graph.flows
				.find((flow) => flow.id === link.from)
				?.steps.find((step) => step.id === link.step);
			const uri = sender?.uri ?? link.step;
			return {
				id: `${link.from}/${link.step}->${link.to}#${index}`,
				type: 'flowlink',
				source: link.from,
				target: link.to,
				data: { kind: link.kind, uri, step: link.step, ...(taken?.has(flowLinkKey(link.from, link.step, link.to)) ? { lit: true } : {}) },
				label: flowEdgeWords(link.kind, uri),
				markerEnd: ARROW,
				deletable: false,
				selectable: false,
				ariaLabel: `${link.kind} ${uri}: from flow ${link.from} to flow ${link.to}`
			};
		});

	return { nodes, edges };
}

function flowLabel(data: FlowNodeData): string {
	const { flow } = data;
	const parts = [`Flow ${flow.id}`];
	if (flow.name) parts.push(flow.name);
	if (flow.entry) parts.push('entry flow');
	parts.push(`${flow.steps.length} ${flow.steps.length === 1 ? 'step' : 'steps'}`);
	const problems = describeDiagnostics(data.diagnostics);
	if (problems) parts.push(problems);
	if (data.change) parts.push(data.change);
	if (data.tracing) parts.push(data.lit ? `the execution ${litSentence(data.lit, formatDuration)}` : 'not on the path of the execution');
	return parts.join(', ');
}

export interface FlowCanvasInput {
	flow: FlowNode;
	diagnostics?: readonly Diagnostic[];
	changes?: Changes;
	/** The id of the selected step. */
	selected?: string;
	/** In Trace mode: the steps the selected execution went through (empty when none is selected). */
	lit?: ReadonlyMap<string, LitNode>;
	/** In Trace mode: the links the execution took, by edge id (`step->target#index`). */
	taken?: ReadonlySet<string>;
}

/** The flow canvas: one node per step, one edge per link between steps. */
export function flowCanvas({
	flow,
	diagnostics = [],
	changes,
	selected,
	lit,
	taken
}: FlowCanvasInput): { nodes: StepCanvasNode[]; edges: StepCanvasEdge[] } {
	const flowAdded = changes?.flowsAdded.includes(flow.id) ?? false;
	const stepChanges = new Map(
		(changes?.steps ?? [])
			.filter((change) => change.flow === flow.id)
			.map((change) => [change.step, change])
	);
	const ids = new Set(flow.steps.map((step) => step.id));

	const nodes = flow.steps.map((step): StepCanvasNode => {
		const data: StepNodeData = {
			flowId: flow.id,
			step,
			diagnostics: count(diagnosticsOf(diagnostics, flow.id, step.id))
		};
		const change = stepChanges.get(step.id);
		if (flowAdded || change?.change === 'added') data.change = 'added';
		else if (change?.change === 'changed') {
			data.change = 'changed';
			if (change.options?.length) data.changedOptions = [...change.options];
		}
		if (lit && lit.size > 0) {
			data.tracing = true;
			const node = lit.get(step.id);
			if (node) data.lit = node;
		}
		return {
			id: step.id,
			type: 'step',
			position: { x: 0, y: 0 },
			...(lit ? NODE_SIZE.stepTrace : NODE_SIZE.step),
			data,
			selected: step.id === selected,
			draggable: false,
			connectable: false,
			deletable: false,
			ariaLabel: stepLabel(data)
		};
	});

	const edges: StepCanvasEdge[] = [];
	for (const step of flow.steps) {
		step.links.forEach((link, index) => {
			if (!ids.has(link.target)) return;
			const data: StepEdgeData = { kind: link.kind };
			if (taken?.has(`${step.id}->${link.target}#${index}`)) data.lit = true;
			if (link.rule) data.rule = link.rule;
			if (link.expression) {
				data.condition = link.language ? `${link.language} ${link.expression}` : link.expression;
				data.short = shorten(link.expression);
			}
			const words = stepEdgeWords(data);
			edges.push({
				id: `${step.id}->${link.target}#${index}`,
				type: 'steplink',
				source: step.id,
				target: link.target,
				data,
				...(words ? { label: words } : {}),
				markerEnd: ARROW,
				deletable: false,
				selectable: false,
				ariaLabel: edgeLabel(step.id, link)
			});
		});
	}

	return { nodes, edges };
}

function stepLabel(data: StepNodeData): string {
	const { step } = data;
	const parts = [`Step ${step.id}`, STEP_KIND_LABEL[step.kind], step.function];
	const problems = describeDiagnostics(data.diagnostics);
	if (problems) parts.push(problems);
	if (data.change) parts.push(data.change);
	if (data.tracing) parts.push(data.lit ? `the execution ${litSentence(data.lit, formatDuration)}` : 'not on the path of the execution');
	return parts.join(', ');
}

function edgeLabel(from: string, link: StepLink): string {
	const kind = link.kind === 'next' ? 'next' : link.kind === 'branch' ? `branch ${link.rule ?? ''}`.trim() : link.kind;
	return `${kind}: from ${from} to ${link.target}${link.expression ? `, if ${link.expression}` : ''}`;
}

/** The words on a message path between flows: its kind and the URI of the sending step. */
export function flowEdgeWords(kind: string, uri: string): string {
	return `${kind} ${uri}`;
}

/**
 * The words on a link between steps: nothing for `next`, the rule and a
 * short form of the condition for a branch, the kind for the others.
 */
export function stepEdgeWords(data: StepEdgeData): string {
	if (data.kind === 'next') return '';
	if (data.kind === 'branch') return [data.rule, data.short].filter(Boolean).join(' ');
	return data.kind;
}
