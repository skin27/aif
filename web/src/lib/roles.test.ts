import { describe, expect, it } from 'vitest';
import type { ChangeRequest, SessionInfo } from './api/types.ts';
import {
	decisionsOf,
	hasRole,
	highestRole,
	noteAuthorText,
	payloadActionRefusal,
	payloadRefusal,
	rationaleCaption,
	refusal,
	requesterText,
	rolesUpTo,
	versionAuthorText
} from './roles.ts';

function sessionAs(id: string, roles: SessionInfo['roles']): SessionInfo {
	return { mode: 'oidc', authenticated: true, user: { id, name: id.toUpperCase() }, roles, payloads: false };
}

const ann = { id: 'ann', name: 'Ann' };
const byAssistant = (user = ann): Pick<ChangeRequest, 'requestedBy'> => ({ requestedBy: { kind: 'assistant', user } });

describe('roles', () => {
	it('are had when listed: the list is complete', () => {
		expect(hasRole(['viewer', 'operator'], 'operator')).toBe(true);
		expect(hasRole(['viewer'], 'operator')).toBe(false);
		expect(hasRole(undefined, 'viewer')).toBe(false);
		expect(highestRole(['viewer', 'operator', 'approver'])).toBe('approver');
		expect(highestRole([])).toBeUndefined();
		expect(rolesUpTo('approver')).toEqual(['viewer', 'operator', 'approver']);
	});

	it('say why an action is not allowed, naming the role it needs and the one the user has', () => {
		expect(refusal(['viewer'], 'operator', 'Play and Stop')).toBe('Play and Stop needs the role operator; your highest role is viewer.');
		expect(refusal([], 'viewer', 'Reading')).toBe('Reading needs the role viewer; you have no role.');
		expect(refusal(['viewer', 'operator'], 'operator', 'Play')).toBeUndefined();
	});
});

describe('deciding a change request', () => {
	it('an approver approves and rejects any', () => {
		const may = decisionsOf(sessionAs('bob', ['viewer', 'operator', 'approver']), byAssistant());
		expect(may).toEqual({ approve: true, reject: true, withdraw: false });
	});

	it("an operator withdraws only the assistant's proposal of their own conversation, and is told why not Approve", () => {
		const own = decisionsOf(sessionAs('ann', ['viewer', 'operator']), byAssistant());
		expect(own).toMatchObject({ approve: false, reject: true, withdraw: true, approveWhy: expect.stringContaining('approver') });

		expect(decisionsOf(sessionAs('bob', ['viewer', 'operator']), byAssistant())).toMatchObject({ approve: false, reject: false });
		expect(decisionsOf(sessionAs('ann', ['viewer', 'operator']), { requestedBy: { kind: 'sentinel' } })).toMatchObject({ reject: false });
		expect(decisionsOf(sessionAs('ann', ['viewer', 'operator']), { requestedBy: { kind: 'mcp', user: ann } })).toMatchObject({ reject: false });
	});

	it('a viewer neither approves nor rejects, and sees why', () => {
		const may = decisionsOf(sessionAs('ann', ['viewer']), byAssistant());
		expect(may).toMatchObject({ approve: false, reject: false, withdraw: false });
		expect(may.approveWhy).toBe('Approving a change request needs the role approver; your highest role is viewer.');
	});
});

describe('attribution in words', () => {
	it('names who proposed a change request and whose words the rationale is', () => {
		expect(requesterText(byAssistant())).toBe("the assistant, in Ann's conversation");
		expect(requesterText({ requestedBy: { kind: 'sentinel' } })).toBe('the sentinel');
		expect(requesterText({ requestedBy: { kind: 'mcp', user: ann } })).toBe("an MCP client, with Ann's token");
		expect(rationaleCaption({ requestedBy: { kind: 'sentinel' } })).toBe("The sentinel's words");
		expect(rationaleCaption(byAssistant())).toBe("The assistant's words");
	});

	it('says who wrote a note and who made a version', () => {
		expect(noteAuthorText({ author: 'human', by: 'Ann' })).toBe('By Ann');
		expect(noteAuthorText({ author: 'ai', by: 'sentinel' })).toBe('By the sentinel (AI)');
		expect(noteAuthorText({ author: 'ai', by: 'Ann' })).toBe('By an agent (AI), for Ann');
		expect(versionAuthorText({ author: 'human', by: ann })).toBe('by Ann');
		expect(versionAuthorText({ author: 'ai', by: ann })).toBe('by an agent (AI), for Ann');
	});
});

describe('approving a replay with corrections', () => {
	const replay = (set: Record<string, string> | undefined, unset?: string[]) => ({
		...byAssistant(),
		kind: 'replay' as const,
		replay: { traceId: 't', state: 's', ...(set ? { set } : {}), ...(unset ? { unset } : {}) }
	});
	const approver = (payloads: boolean): SessionInfo => ({ ...sessionAs('ann', ['viewer', 'operator', 'approver']), payloads });

	it('needs access to payloads as well as the role approver, and says why; rejecting does not', () => {
		expect(decisionsOf(approver(false), replay({ amount: '70' }))).toEqual({
			approve: false,
			reject: true,
			withdraw: false,
			approveWhy:
				"Approving a replay that sets or removes headers needs access to payloads, which you do not have. It is granted apart from the roles (in the identity provider's payload group), never to a token."
		});
		expect(decisionsOf(approver(false), replay(undefined, ['X-Customer'])).approve).toBe(false);
		expect(decisionsOf(approver(true), replay({ amount: '70' })).approve).toBe(true);
		// A replay as it was, and any other change, need the role only.
		expect(decisionsOf(approver(false), replay({})).approve).toBe(true);
		expect(decisionsOf(approver(false), { ...byAssistant(), kind: 'deploy' }).approve).toBe(true);
	});
});

describe('access to payloads', () => {
	it('is held beside the roles: an admin without it is refused, a viewer with it is not', () => {
		expect(payloadRefusal(true, 'Reading a payload')).toBeUndefined();
		expect(payloadRefusal(false, 'Reading a payload')).toBe(
			"Reading a payload needs access to payloads, which you do not have. It is granted apart from the roles (in the identity provider's payload group), never to a token."
		);
		expect(payloadRefusal(undefined, 'Sharing')).toContain('needs access to payloads');
		expect(payloadActionRefusal({ roles: ['viewer', 'operator', 'approver', 'admin'], payloads: false }, 'operator', 'Edit and replay')).toContain('needs access to payloads');
		expect(payloadActionRefusal({ roles: ['viewer'], payloads: true }, 'operator', 'Edit and replay')).toBe('Edit and replay needs the role operator; your highest role is viewer.');
		expect(payloadActionRefusal({ roles: ['viewer', 'operator'], payloads: true }, 'operator', 'Edit and replay')).toBeUndefined();
		expect(payloadActionRefusal(undefined, 'viewer', 'Reading')).toBe('Reading needs the role viewer; you have no role.');
	});
});
