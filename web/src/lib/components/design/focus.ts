// Moving to where a diagnostic points: the step and its option, or the place
// in the source. Shared by the draft bar and the source editor.

import type { Diagnostic } from '#lib/api/types.ts';
import type { DesignState } from '#lib/stores/design.svelte.ts';
import type { UiStore } from '#lib/stores/ui.svelte.ts';

export function goToDiagnostic(design: DesignState, ui: UiStore, diagnostic: Diagnostic): void {
	const { flow, step, option, line, col } = diagnostic;
	if (flow && step) {
		ui.focus = { flow, step, option };
		design.go({ flow, step, select: undefined, tab: 'config', rev: undefined });
	} else if (flow && !line) {
		design.go({ flow, step: undefined, select: undefined, tab: 'config', rev: undefined });
	} else {
		ui.focus = { line: line ?? 1, col: col ?? 1 };
		design.go({ flow: undefined, step: undefined, select: undefined, tab: 'config', rev: undefined });
	}
}

/** Where a diagnostic is, in words: `intake / tick, option period, line 3:7`. */
export function placeOf(diagnostic: Diagnostic): string {
	const parts: string[] = [];
	if (diagnostic.flow) parts.push(diagnostic.step ? `${diagnostic.flow} / ${diagnostic.step}` : diagnostic.flow);
	if (diagnostic.option) parts.push(`option ${diagnostic.option}`);
	if (diagnostic.line) parts.push(`line ${diagnostic.line}${diagnostic.col ? `:${diagnostic.col}` : ''}`);
	return parts.join(', ');
}
