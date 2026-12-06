// What a version may touch outside its process (its capabilities), and
// which of them DIF's sandbox cannot grant on its own terms (`ungrantable`:
// a target known only per message, such as `${host}:443`, or `*`). A version
// with an ungrantable capability is refused by deploy and by Play (422,
// `code: ungrantable`); the page says so before either is tried.

import type { Capability, Problem } from './api/types.ts';

export function capabilityKey(capability: Capability): string {
	return `${capability.kind}\u0000${capability.target}\u0000${capability.flow ?? ''}\u0000${capability.step ?? ''}`;
}

/** The capabilities, each marked when the sandbox cannot grant it. */
export function markUngrantable(
	all: readonly Capability[] | undefined,
	ungrantable: readonly Capability[] | undefined
): { capability: Capability; ungrantable: boolean }[] {
	const refused = new Set((ungrantable ?? []).map(capabilityKey));
	const listed = (all ?? []).map((capability) => ({ capability, ungrantable: refused.has(capabilityKey(capability)) }));
	const known = new Set((all ?? []).map(capabilityKey));
	for (const capability of ungrantable ?? []) {
		if (!known.has(capabilityKey(capability))) listed.push({ capability, ungrantable: true });
	}
	return listed;
}

/** A capability in a few words, such as "net.connect ${host}:443". */
export function capabilityText(capability: Capability): string {
	return `${capability.kind} ${capability.target}`;
}

/** The ungrantable capabilities in one line, each kind and target once. */
export function ungrantableList(capabilities: readonly Capability[]): string {
	return [...new Set(capabilities.map(capabilityText))].join(', ');
}

/** The capabilities of a 422 `ungrantable`, or `undefined` for any other problem. */
export function ungrantableOf(problem: Pick<Problem, 'code' | 'capabilities'> | undefined): Capability[] | undefined {
	if (problem?.code !== 'ungrantable') return undefined;
	return problem.capabilities ?? [];
}

/** What it means that a version has ungrantable capabilities, in a sentence. */
export function ungrantableWarning(version: number | 'draft', capabilities: readonly Capability[]): string {
	const what = version === 'draft' ? 'This draft' : `Version ${version}`;
	const verb = version === 'draft' ? 'Its version can be saved, but not deployed or played' : 'The Factory refuses to deploy or play it';
	return `${what} needs ${capabilities.length === 1 ? 'a capability' : 'capabilities'} the sandbox cannot grant: ${ungrantableList(capabilities)}. ${verb} until ${capabilities.length === 1 ? 'it is' : 'they are'} gone.`;
}
