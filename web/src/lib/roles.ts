// What a user's roles allow, as pure functions of the session the Factory
// reported. The roles are cumulative (each includes those before it), and a
// list of them is always complete, so a role is had when it is in the list.
// The Factory decides; these only hide or disable what it would refuse, and
// say why, so that a person is not offered what they cannot do.

import type { ChangeRequest, Role, SessionInfo, UserRef } from './api/types.ts';

export const ROLES: readonly Role[] = ['viewer', 'operator', 'approver', 'admin'];

/** What each role adds, in a few words. */
export const ROLE_DOES: Record<Role, string> = {
	viewer: 'looks at everything',
	operator: 'also plays, stops, scales, edits, deploys, writes notes and talks with the assistant',
	approver: 'also approves and rejects change requests',
	admin: "also reads other users' conversations, manages their tokens and sets the sentinel's schedule"
};

/** Whether `roles` hold `role`. */
export function hasRole(roles: readonly Role[] | undefined, role: Role): boolean {
	return roles?.includes(role) ?? false;
}

/** The highest role of a list, or `undefined` for none. */
export function highestRole(roles: readonly Role[] | undefined): Role | undefined {
	for (let index = ROLES.length - 1; index >= 0; index--) {
		const role = ROLES[index]!;
		if (hasRole(roles, role)) return role;
	}
	return undefined;
}

/** The roles up to and with `role`: what the Factory completes a token's roles to. */
export function rolesUpTo(role: Role): Role[] {
	return ROLES.slice(0, ROLES.indexOf(role) + 1);
}

/**
 * Why `roles` do not allow what needs `role`, in one sentence; `undefined`
 * when they do. `what` names the action, such as "Play and Stop".
 */
export function refusal(roles: readonly Role[] | undefined, role: Role, what: string): string | undefined {
	if (hasRole(roles, role)) return undefined;
	const highest = highestRole(roles);
	const yours = highest ? `your highest role is ${highest}` : 'you have no role';
	return `${what} needs the role ${role}; ${yours}.`;
}

/**
 * Why a session without access to payloads cannot do `what`, in one
 * sentence; `undefined` when it has access. Access to payloads is held
 * beside the roles, by no role implied, and never by a token.
 */
export function payloadRefusal(payloads: boolean | undefined, what: string): string | undefined {
	if (payloads) return undefined;
	return `${what} needs access to payloads, which you do not have. It is granted apart from the roles (in the identity provider's payload group), never to a token.`;
}

/**
 * Why `what`, which needs `role` and access to payloads, is not allowed; the
 * role is said first. `undefined` when it is allowed.
 */
export function payloadActionRefusal(
	session: Pick<SessionInfo, 'roles' | 'payloads'> | undefined,
	role: Role,
	what: string
): string | undefined {
	return refusal(session?.roles, role, what) ?? payloadRefusal(session?.payloads, what);
}

/** Whether two user references name the same user. */
export function sameUser(a: UserRef | undefined, b: UserRef | undefined): boolean {
	return a !== undefined && b !== undefined && a.id === b.id;
}

/**
 * How the session may decide a change request. An approver approves and
 * rejects any; an operator only withdraws (rejects) what the assistant
 * proposed in a conversation of their own; anyone else neither.
 */
export interface Decisions {
	approve: boolean;
	/** Reject, or for an operator its own assistant's proposal: withdraw. */
	reject: boolean;
	/** Whether rejecting is withdrawing one's own proposal (an operator, not an approver). */
	withdraw: boolean;
	/** Why Approve is not offered, when it is not. */
	approveWhy?: string;
}

/** Whether a change request is a replay that sets or removes headers: its approver must see what is set. */
export function correctsPayload(change: Pick<ChangeRequest, 'kind' | 'replay'>): boolean {
	return change.kind === 'replay' && (Object.keys(change.replay?.set ?? {}).length > 0 || (change.replay?.unset?.length ?? 0) > 0);
}

export function decisionsOf(
	session: SessionInfo | undefined,
	change: Pick<ChangeRequest, 'requestedBy'> & Partial<Pick<ChangeRequest, 'kind' | 'replay'>>
): Decisions {
	const roles = session?.roles;
	if (hasRole(roles, 'approver')) {
		// A replay with corrections: approving it needs access to payloads too. Rejecting does not.
		const corrections = change.kind !== undefined && correctsPayload({ kind: change.kind, replay: change.replay });
		const why = corrections ? payloadRefusal(session?.payloads, 'Approving a replay that sets or removes headers') : undefined;
		return why ? { approve: false, reject: true, withdraw: false, approveWhy: why } : { approve: true, reject: true, withdraw: false };
	}
	const why = refusal(roles, 'approver', 'Approving a change request');
	const own =
		hasRole(roles, 'operator') && change.requestedBy?.kind === 'assistant' && sameUser(change.requestedBy.user, session?.user);
	return own ? { approve: false, reject: true, withdraw: true, approveWhy: why } : { approve: false, reject: false, withdraw: false, approveWhy: why };
}

/** Who proposed a change request, in words: "the assistant, for Ann", "the sentinel", "an MCP client, with Ann's token". */
export function requesterText(change: Pick<ChangeRequest, 'requestedBy'>): string {
	const by = change.requestedBy;
	const name = by?.user?.name;
	switch (by?.kind) {
		case 'sentinel':
			return 'the sentinel';
		case 'mcp':
			return name ? `an MCP client, with ${name}'s token` : 'an MCP client';
		default:
			return name ? `the assistant, in ${name}'s conversation` : 'the assistant';
	}
}

/** Whose words the rationale of a change request is. */
export function rationaleCaption(change: Pick<ChangeRequest, 'requestedBy'>): string {
	switch (change.requestedBy?.kind) {
		case 'sentinel':
			return "The sentinel's words";
		case 'mcp':
			return "The MCP client's words";
		default:
			return "The assistant's words";
	}
}

/** Who wrote a note, in words. `by` is a name, or `sentinel`. */
export function noteAuthorText(note: { author: 'human' | 'ai'; by?: string }): string {
	if (note.author === 'human') return note.by ? `By ${note.by}` : 'By a person';
	if (note.by === 'sentinel') return 'By the sentinel (AI)';
	return note.by ? `By an agent (AI), for ${note.by}` : 'By an agent (AI)';
}

/** Who made a version, in words. */
export function versionAuthorText(version: { author: 'human' | 'ai'; by?: UserRef }): string {
	const name = version.by?.name;
	if (version.author === 'human') return name ? `by ${name}` : 'by a person';
	if (version.by?.id === 'sentinel') return 'by the sentinel (AI)';
	return name ? `by an agent (AI), for ${name}` : 'by an agent (AI)';
}
