/**
 * Generated from api/openapi.yaml by `npm run gen:api`. Do not edit:
 * change the contract and generate again.
 */

export interface paths {
    "/api/health": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Whether the Factory is up. Needs no credentials. */
        get: operations["getHealth"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/session": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Who the request is from: the Factory's mode, whether the request is authenticated, its user and its roles. It needs no credentials and never answers 401. Without a valid session or token (an invalid token included) it answers `authenticated: false`, without a user and with no roles; the web UI then offers `/auth/login`. In `open` mode a request without a token is the user `local` with every role. With a token, the roles are the token's. */
        get: operations["getSession"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Every integration, sorted by name. */
        get: operations["listIntegrations"];
        put?: never;
        /** Creates an integration with version 1 from a DIL document. It is created stopped. The document is validated first: one that does not pass is refused with 422 and its diagnostics. A runtime can still refuse a valid document when it starts (a port in use, a system it cannot reach); the integration then reads `failed` with the reason. A document that needs a capability the sandbox cannot grant is still created, so that it can be fixed in a draft; Play refuses it (422, `code: ungrantable`) until a version that can be granted is deployed. */
        post: operations["createIntegration"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        /** One integration with its flows and runtime instances. */
        get: operations["getIntegration"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/play": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Sets the desired state to running. Answers at once with the state as it is then, usually `starting`; what follows arrives on /api/events. Play on an integration that already runs changes nothing. Play of an integration whose deployed version needs a capability the sandbox cannot grant is refused with 422 and `code: ungrantable` (a version made by create, or deployed before slice 6; after an upgrade to slice 6 a runtime of such a version is not started again, and its integration reads `failed` with the reason). */
        post: operations["playIntegration"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/stop": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Sets the desired state to stopped. The runtime drains and exits; the counts stay. Stop on a stopped integration changes nothing. */
        post: operations["stopIntegration"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/scale": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Sets how many instances of the integration should run. While it runs, instances are added or removed now; while it is stopped, the number is used at the next Play. The number must be within the integration's `scaling` bounds (400 with `code: out-of-bounds` otherwise); a `singleton` integration cannot run more than one (409 with `code: singleton`, whose `detail` names the source that makes it one). Scaling to the number it already has changes no instance. A scale by a person while autoscaling is on turns autoscaling off, also when the number is the one it has, so that the number stays: the answer's `scaling.autoscale` then has `enabled: false` and `disabled`, with `cause: scale` and the user. */
        post: operations["scaleIntegration"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/scaling": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        get?: never;
        /** Sets the bounds within which the integration may be scaled and, when `autoscale` is given, its autoscaling (all of it; absent, autoscaling stays as it is). For a `singleton`, `maxReplicas` above 1 and `autoscale.enabled: true` are refused (409, `code: singleton`). When the replicas it should run fall outside the new bounds, they are brought within them; that does not turn autoscaling off. Enabling autoscaling clears `autoscale.disabled`. */
        put: operations["setScaling"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/stats": {
        parameters: {
            query?: {
                /** @description One flow of the integration: its buckets instead of the integration's. A flow that no runtime ever reported answers zero buckets of the range, not 404. */
                flow?: string;
                /** @description How many minutes back from now. Default 60, at most 1440. */
                minutes?: number;
            };
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        /** Per minute, what the integration processed. One bucket for every minute of the range, oldest first, also for minutes in which nothing happened. */
        get: operations["getIntegrationStats"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/versions": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        /** Every version of the integration, newest first. */
        get: operations["listVersions"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/versions/{version}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
                version: components["parameters"]["VersionNumber"];
            };
            cookie?: never;
        };
        /** One version with its source and its graph. */
        get: operations["getVersion"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/draft": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        /** The draft of the integration. There is at most one; it is kept until it is saved as a version or discarded, also across restarts of the Factory. */
        get: operations["getDraft"];
        /** Replaces the source of the draft (creating the draft when there is none) and validates it. A source that does not pass is still kept as the draft: the answer is 200 with `validation.valid` false. Use this to edit the whole document as text. */
        put: operations["putDraft"];
        post?: never;
        /** Discards the draft. Discarding when there is none changes nothing. */
        delete: operations["discardDraft"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/draft/edits": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Applies edits to the draft, in order, and validates the result. When there is no draft, one is first made from `baseVersion` (default: the latest version). The edits change the canonical form of the document, and the draft's source becomes that form printed as DIL text: an edited draft keeps no comments and no hand formatting of the source it came from. All edits apply or none: an edit that names a flow or step the draft does not have answers 422 and changes nothing. A value the step does not accept is applied, and the validation of the answer says what is wrong with it. */
        post: operations["editDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/draft/save": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Saves the draft as the next version and discards the draft. The draft is validated again first. Saving does not deploy. */
        post: operations["saveDraft"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/deploy": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Makes a version the deployed one. It is validated again first. When the integration runs, its instances are replaced as its `scaling` class says (a singleton: the old one drains and stops, then the new one starts; a scalable one: one instance at a time), and the summary carries a `rollout`. When the new version does not become ready within the rollout deadline, the Factory deploys the version before it again (`rollout.phase: reverted`, with the reason). When it is stopped, only the deployed version changes. Deploying the version that is deployed changes nothing. Counts are kept across versions. The new version's instances run with exactly the grants of its capabilities; a version that needs a capability the sandbox cannot grant is refused with 422 and `code: ungrantable`, and nothing changes. A deploy that makes the integration a singleton turns its autoscaling off (`scaling.autoscale.disabled.cause: singleton`). */
        post: operations["deployVersion"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/diff": {
        parameters: {
            query: {
                /** @description A version number, or `draft`. */
                from: components["schemas"]["Revision"];
                /** @description A version number, or `draft`. */
                to: components["schemas"]["Revision"];
            };
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        /** The difference between two revisions: a line diff of their canonical DIL text (so that formatting and comments do not show as changes), and what changed in their structure. */
        get: operations["getDiff"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/notes": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        /** Every note of the integration, of the integration itself, its flows and its steps. */
        get: operations["listNotes"];
        /** Sets the note of a target: the integration (no flow, no step), a flow (a flow, no step) or a step (both). A target has at most one note. Notes belong to the integration, not to a version: a note on a flow or step that a later version does not have stays, and is listed. The note is stored with `author: human` and `by` the caller's name. A person may replace any note, a person's or an agent's. An agent may not: the assistant's, the sentinel's and the MCP endpoint's `set_note` never replaces a note whose `author` is `human`; such a call is a tool error for the agent, and the note stays. */
        put: operations["putNote"];
        post?: never;
        /** Deletes the note of a target. Deleting a note that does not exist changes nothing. A person may delete any note; no agent (the assistant, the sentinel, the MCP endpoint) ever deletes a note whose `author` is `human`. */
        delete: operations["deleteNote"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/tracing": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        get?: never;
        /** Sets what the integration's runtimes record in their message history: its trace profile (see Tracing). Every runtime of the integration is restarted with it, one instance at a time for a scalable integration, as a rollout of its version onto itself; what an instance recorded before stays readable while the instance lives, unless the profile is `off`. Setting the profile it has changes nothing. */
        put: operations["setTracing"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/traces": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        /**
         * The executions of messages that ended, newest first, from the message history of every instance of the integration, merged by the time they ended. Transitions only: never a header value or a body.
         * @description The Factory asks every instance that runs (ready or not) for the executions it retained that match, and merges them; it stores none. An execution ends with one of DIF's `exchange.*` transitions; one still running is not listed (it appears in `trace-events` when it ends). `instances` says, per instance, whether it answered: an instance that is unreachable, keeps no history, or did not answer within 5 seconds is listed with why, and the answer is still 200 with what the others gave (`complete: false`). When the integration records nothing (profile `off`), the list is empty and every instance says `no-history`.
         */
        get: operations["listTraces"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/traces/{traceId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
                /** @description A trace's `id`, as `GET /traces` gives it. */
                traceId: components["parameters"]["TraceId"];
            };
            cookie?: never;
        };
        /** One execution: every transition it made, in the order its instance logged them, with the state ids that its payloads and replays are read by. Transitions only: never a header value or a body. */
        get: operations["getTrace"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/traces/{traceId}/states/{stateId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
                /** @description A trace's `id`, as `GET /traces` gives it. */
                traceId: components["parameters"]["TraceId"];
                /** @description A state id of a transition of the trace, as `TraceTransition.state` gives it. */
                stateId: string;
            };
            cookie?: never;
        };
        /** The message as it was at a state of the trace, and with `parent=true` at its parent state too: a step's output and input. It holds payloads: it needs access to payloads (see "Trace mode and replay"), each read is audited, and nothing of it is stored in the Factory. */
        get: operations["getTraceState"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/traces/{traceId}/replay": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
                /** @description A trace's `id`, as `GET /traces` gives it. */
                traceId: components["parameters"]["TraceId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Replays the message of the trace from one of its states, on the instance that holds it: the message is put together as it was there and continues its flow, after the step that made the state or at `from`. With `dryRun: true` it plans and reports, and replays nothing. A replay that is not a dry run must send the `dryRunHash` of a dry run of the same request, made by the same user less than 10 minutes before (409 with `code: no-dry-run` otherwise): a person always sees the dry run first.
         * @description Corrections (`set`, `unset`, `body`) change the message before it continues; a request with any of them needs access to payloads too (the corrections are made by someone who read the message). A state whose message has `incomplete` keys (values the history did not store) cannot be replayed: the dry run says so in its item's `error`, and the replay is refused with 422 and `code: incomplete`. A message whose last execution completed (or whose replay completed) is not replayed again: the dry run's item says so in `skipped`, and a client offers no replay after such a dry run. The replay runs in the runtime as DIF's replay does: it is a new execution of the same `Message-Id`, whose first transition is `replayed`, so the trace with `related=true` then shows both. Each replay and each dry run is audited, without the values of the corrections.
         */
        post: operations["replayTrace"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/trace-events": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        /**
         * The executions of the integration as they end, as server-sent events.
         * @description A `text/event-stream`, for Trace mode's live list. While at least one stream of an integration is open, the Factory follows the message history of each of its instances (DIF's `/history?after=`, about every 2 seconds) from the moment the stream opened; it follows none otherwise. Nothing before the stream opened is sent: a client reads `GET /traces` first, then appends what this stream sends, keyed by `id`. The same filters as `GET /traces` (`flow`, `step`, `status`). An event `ping` every 15 seconds, as on `/api/events`. The stream is closed as `/api/events` is, when its session or token ends.
         *
         *     Event `trace.appended`: data is a TraceSummary.
         *     Event `trace.gap`: data is a TraceGap: some executions of an instance were not seen (its history dropped them before they were read, or the instance was replaced). A client shows the gap; it is not an error.
         *     Event `ping`: data is a Ping.
         */
        get: operations["streamTraceEvents"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/integrations/{id}/sandbox-runs": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Runs one message through one flow of the integration's draft or of a version, in the workbench, not in a runtime: DIF's `dif_trace`, under an empty sandbox, step by step. Labelled as a sandbox run wherever it is shown. Nothing that runs is touched, and nothing is recorded.
         * @description A flow whose steps (other than its source) reach outside their process cannot run here: 422 with `code: not-hermetic`, whose `capabilities` lists what it needs. The message is the request's: a client may prefill it from a state it read (which needs access to payloads to read), but this operation itself reads no history.
         */
        post: operations["runInSandbox"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/catalog": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Every step the runtimes of this Factory offer, one entry per name and kind, sorted by name then kind. */
        get: operations["listCatalog"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/catalog/{name}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The name of a step, such as `setbody` or `queue`. */
                name: string;
            };
            cookie?: never;
        };
        /** A step with every kind it has, each with its options. */
        get: operations["getCatalogEntry"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/assistant": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Whether the assistant can answer, and with which model. It cannot when the Factory has no credentials for the model's API; `reason` then says how to give it some. */
        get: operations["getAssistant"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/chat/sessions": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Conversations, newest first, without their messages. At most 100. With `kind: user` (the default), conversations with people: without `user`, the caller's own; an admin may ask for another user's or for everyone's. With `kind: sentinel`, the sentinel's runs, which every viewer may read; `user` is then ignored. */
        get: operations["listChatSessions"];
        put?: never;
        /** Starts a conversation with no messages, owned by the caller. */
        post: operations["createChatSession"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/chat/sessions/{sessionId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        /** A conversation with every message. One's own, a sentinel run (any viewer), or, for an admin, anyone's. Another user's conversation is 404 to anyone but an admin. */
        get: operations["getChatSession"];
        put?: never;
        post?: never;
        /** Deletes a conversation and its messages. Its change requests stay (they are part of the audit), with `sessionId` kept as it was. Only its owner deletes a conversation; an admin also deletes sentinel runs. An admin asking to delete another user's conversation gets 403 `forbidden`; anyone else gets 404. */
        delete: operations["deleteChatSession"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/chat/sessions/{sessionId}/messages": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * Sends a message of the user and answers the assistant's turn as a stream of server-sent events (read it with `fetch`, not `EventSource`, since this is a POST). The turn runs on the Factory: a client that disconnects does not stop it, and what it says is kept in the conversation either way. One turn at a time per conversation. Only the owner writes to a conversation: an admin sending to another user's conversation, or anyone sending to a sentinel run, gets 403 `forbidden`; another user's conversation is 404 to anyone but an admin. The assistant's tools act as the owner: a note it writes has `by` the owner's name, and a change it proposes has `requestedBy` `{kind: assistant, user: <the owner>}`.
         * @description Events, each with a ChatEvent as data, in this order: one `turn.start`; then any number of `text.delta`, `tool.start`, `tool.end`, `ui.directive` and `change.created`, interleaved as the turn goes; then exactly one `turn.end` (also after an error, with `stopReason: error`). An event `ping` every 15 seconds while the turn runs.
         */
        post: operations["sendChatMessage"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/chat/sessions/{sessionId}/shares": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Shares the message at one state of a trace with the assistant, in a conversation of the caller's own: the only way a payload reaches the assistant. The Factory reads the state (as `GET .../states/{stateId}` does, masked and capped the same way, and audited), and adds it to the conversation as a message of role `share`. The assistant reads it at its next turn as untrusted data the user gave it; it is stored with the conversation and deleted with it. Not while a turn runs (409). */
        post: operations["sharePayload"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/changes": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Change requests, newest first. At most 200. */
        get: operations["listChangeRequests"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/changes/{changeId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                changeId: components["parameters"]["ChangeId"];
            };
            cookie?: never;
        };
        /** One change request, with everything a human needs to decide. */
        get: operations["getChangeRequest"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/changes/{changeId}/approve": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                changeId: components["parameters"]["ChangeId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Approves a pending change request and executes it. `payloadHash` must be the hash of the change as the human saw it: when the change no longer matches (the integration moved on since it was proposed, so that executing it would do something else than what was shown), the approval is refused with 409 and the request becomes `stale`. Executing a deploy, play or stop does what the REST call of that name does. The outcome is told to the assistant in its conversation (for `requestedBy.kind: mcp` there is none: the client reads the change request). Only an approver decides, and only with a session: a request authenticated by a token gets 403 `forbidden`. An approver may approve a change proposed in their own conversation. The approver is recorded as `decidedBy`. */
        post: operations["approveChangeRequest"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/changes/{changeId}/reject": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                changeId: components["parameters"]["ChangeId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Rejects a pending change request. Nothing is executed. The assistant is told, in the conversation that proposed it. An approver may reject any change request. An operator may reject only one proposed in a conversation of their own (`requestedBy.kind: assistant` and `requestedBy.user` is the caller), which withdraws it; any other change request gets 403 `forbidden`, whose `detail` names the role approver. Hence `x-aif-role: operator`, the least role that can reject anything. As for approval, a request authenticated by a token gets 403 `forbidden`. Whoever rejected it is recorded as `decidedBy`. */
        post: operations["rejectChangeRequest"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/events": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The live state of the fleet, as server-sent events.
         * @description A `text/event-stream`. The first event of every connection is `fleet.snapshot`, with every integration. After that `fleet.delta` events carry only what changed, at most one a second. An event `ping` is sent every 15 seconds, whatever else is sent, so that a client that hears nothing for 40 seconds knows the stream is dead even when the connection still looks open (a proxy can hold it). Nothing is replayed after a reconnect: the snapshot of the new connection is the whole truth, so a client replaces what it has. `Last-Event-ID` is ignored.
         *
         *     Event `fleet.snapshot`: data is a FleetSnapshot.
         *     Event `fleet.delta`: data is a FleetDelta.
         *     Event `ping`: data is a Ping.
         *     Event `change.updated`: data is a ChangeRequest, whenever one is created or decided, so that every open page knows what waits for approval. For a decision, the `note` message with its outcome is stored in the proposing conversation before this event is sent.
         *     Event `chat.updated`: data is a ChatSession (without messages), whenever a conversation is created, deleted (then with `deleted: true`), starts or ends a turn, or gets a message, so that a page showing it from another tab, or after its turn's stream dropped, knows to read it again. A stream gets it only for the conversations its user may read: their own and the sentinel's runs, and for an admin every conversation.
         *     Event `sentinel.updated`: data is a SentinelStatus, whenever a run of the sentinel starts or ends, or its settings change.
         *
         *     The stream is the user's who opened it: it is closed when its session ends (logout, or 12 hours after the sign-in) or its token is deleted or expires, and the reconnect then gets 401.
         */
        get: operations["streamEvents"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/tokens": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Personal access tokens, without their values, newest first. Without `user`, the caller's own; an admin may ask for another user's or for everyone's. A token is listed until 30 days after it expired, then forgotten. */
        get: operations["listTokens"];
        put?: never;
        /** Makes a personal access token of the caller. Its `roles` must be roles the caller has (403 `forbidden`, with `field: roles`, otherwise); they are completed with the roles they include. The answer carries the token's value, once: the Factory keeps only a hash of it and never shows it again. Needs a session (or `open` mode without a token): a request authenticated by a token gets 403 `forbidden`, so that a token cannot make tokens that outlive it. A user has at most 50 tokens, expired ones that are still listed included (409 beyond). */
        post: operations["createToken"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/tokens/{tokenId}": {
        parameters: {
            query?: never;
            header?: never;
            path: {
                tokenId: components["parameters"]["TokenId"];
            };
            cookie?: never;
        };
        get?: never;
        put?: never;
        post?: never;
        /** Deletes a token at once: a request that carries it gets 401 from then on, and a stream on `/api/events` opened with it is closed. One's own token; an admin may delete anyone's. Another user's token is 404 to anyone but an admin. A token may delete itself. */
        delete: operations["deleteToken"];
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/sentinel": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The sentinel: a scheduled run of the assistant that triages the fleet. Whether it is on, how often it runs, when it ran last and will run next, and what its last run did.
         * @description A run first finds, without the model, the integrations that need a look. Failing: state `failed`. Degraded: state `degraded`. Backed up: in each of the last 5 minutes, the most messages in flight at once per ready instance was above a threshold (twice the autoscale target when autoscaling is on, 100 otherwise). When there are none, the run ends there, with `result: idle`, without a conversation and without calling the model.
         *     Otherwise the run is a conversation of its own (`kind: sentinel`, owned by no user, readable by every viewer, deleted after 7 days with its messages; its change requests and notes stay). It starts with a `note` message from the Factory that lists what it found, followed by one turn of the assistant, with the conversation's token budget of 200,000 tokens. The sentinel has the `read` tools, `set_note` and the `mutate` tools; no `ui` tool, and no other `draft` tool, so that it never touches a person's draft. Its notes have `author: ai` and `by: sentinel`, and it writes a note only on a target that has none or has one of the sentinel's, never over a person's. Its change requests have `requestedBy.kind: sentinel`, and it does not propose a change of a kind that an integration already has pending. It never approves or rejects anything.
         *     Without credentials for the model, or when the model's API cannot be reached, a run ends with `result: unavailable` and the integrations it found.
         */
        get: operations["getSentinel"];
        /** Turns the sentinel on or off and sets how often it runs. Turning it on, or changing the interval, schedules the next run one interval from now; turning it off cancels the next run, not one that is running. Kept across restarts of the Factory. Off by default, every 15 minutes. */
        put: operations["setSentinel"];
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/api/sentinel/run": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Starts a run of the sentinel now, also when it is off; the schedule does not change. Answers at once; the run's end arrives as `sentinel.updated`. When a run is running already, nothing more starts and the answer says `running: true`. Without credentials for the model it is refused with 503 and no run is made. */
        post: operations["runSentinel"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/login": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Signs a browser in: redirects it to the issuer, for the authorization code flow with PKCE (S256), a `state` and a `nonce`, which the Factory keeps for 10 minutes in a cookie of its own (`aif_login`, HttpOnly, SameSite=Lax). A page navigates here; it does not fetch it. In `open` mode it answers 404. */
        get: operations["login"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/callback": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /** Where the issuer sends the browser back (`<public URL>/auth/callback` is the redirect URI to register with it). The Factory exchanges the code, verifies the ID token and its `nonce`, maps its claim to roles, starts a session (`Set-Cookie: aif_session`) and redirects to the path `/auth/login` was given. When the sign-in fails it redirects to `/?authError=<word>` without a session. `denied`: the issuer refused or the user cancelled. `expired`: the sign-in took longer than 10 minutes, or its `state` does not match. `failed`: the issuer's answer could not be had or verified. In `open` mode it answers 404. */
        get: operations["loginCallback"];
        put?: never;
        post?: never;
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/auth/logout": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /** Ends the session: the Factory forgets it, so the cookie no longer counts anywhere, clears the cookie, and closes the session's streams on `/api/events`. It does not sign the user out at the issuer. Without a session (in `open` mode, or with a token) it changes nothing. 204, unless the Factory cannot forget the session: then it answers 503, keeps the cookie and the streams, and the user may try again. */
        post: operations["logout"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
    "/mcp": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        get?: never;
        put?: never;
        /**
         * The Factory's MCP endpoint: the assistant's tools, for agents outside the UI. One JSON-RPC message per request, answered as one JSON response.
         * @description Streamable HTTP, in the stateless revision 2026-07-28, as DIF serves it (DIF's `docs/mcp.md`). Each request is answered on its own, without a session. The request carries its revision and client capabilities in `params._meta` (`io.modelcontextprotocol/protocolVersion`, `io.modelcontextprotocol/clientCapabilities`) and the headers `MCP-Protocol-Version`, `Mcp-Method` and, for `tools/call`, `Mcp-Name`, which must match the body (400 with JSON-RPC error -32020 otherwise; a revision the Factory does not serve, 400 with -32022 and the supported list). `server/discover` describes the server (name `aif`, the Factory's version); a result carries `resultType: complete`. As DIF does, `initialize` of the handshake revisions (2025-11-25, 2025-06-18, 2025-03-26, 2024-11-05) is also answered, without minting a session: an `Mcp-Session-Id` is never sent and one that arrives is ignored.
         *     The transport: `Content-Type: application/json` (415 otherwise); a batch is refused (400); a notification gets 202 without a body; any other method than POST gets 405 with `Allow: POST`. The token is checked before the body is read (401 with `WWW-Authenticate`). A request with an `Origin` header is refused with 403: no browser origin is allowed, and there are no CORS headers. A body is capped as a REST body is (413 above). At most 8 requests are served at once (503 with `Retry-After: 1` above that). A client that disconnects cancels its call. Not served: SSE responses and the GET stream, sessions, resources, prompts, progress, and OAuth (a client sends the token as a header).
         *     `tools/list` lists the tools the token's roles allow: the assistant's `read` tools (a viewer), and its `draft` and `mutate` tools (an operator), never its `ui` tools. Each has the name, input schema and description it has for the assistant, a title, DIF's four annotations, and its tier in `_meta` as `aif.dev/tier`. A call answers what the assistant's tool answers, as `structuredContent` and as the same JSON in text; strings from runtimes and documents stay marked `{"untrusted": ...}`. A failing tool is a result with `isError: true` and a message. A tool that does not exist, or that the token's roles do not allow, is the JSON-RPC error -32602 `unknown tool: <name>`, the same for both. A `draft` tool acts as the token's user (a note has `author: ai` and `by` the user's name). A `mutate` tool executes nothing: it creates a change request with `requestedBy` `{kind: mcp, user: <the token's user>}` and no `sessionId`, and answers its id; the client follows it with `GET /api/changes/{changeId}` and the same token. Every call is audited with the user and the token's id, never the arguments.
         */
        post: operations["mcp"];
        delete?: never;
        options?: never;
        head?: never;
        patch?: never;
        trace?: never;
    };
}
export type webhooks = Record<string, never>;
export interface components {
    schemas: {
        /**
         * @description A DNS label: lowercase letters, digits and hyphens, starting with a letter, ending with a letter or digit. It never changes, and later names the Kubernetes resources of the integration.
         * @example orders
         */
        IntegrationId: string;
        Health: {
            /** @enum {string} */
            status: "ok";
            version: string;
        };
        Problem: {
            title: string;
            status: number;
            detail?: string;
            /** @description The name of the request's field the problem is about, when one is (such as `maxReplicas`). */
            field?: string;
            /**
             * @description A stable word for the cases a client tells apart, where one status has several meanings; absent elsewhere. `no-draft`: the 404 of a draft operation on an integration that exists but has no draft. `stale-base`: the 409 of a save whose draft is not based on the latest version. `no-change`: the 409 of a save whose draft does not differ from its base. `invalid-document`: every 422 that refuses a document (with `diagnostics`). `workbench-unavailable`: a 503 because the workbench cannot be reached. `workbench-timeout`: a 503 because the workbench did not answer in time (a large document; trying again later may work). `singleton`: a 409 because the integration may run only one instance. `out-of-bounds`: a 400 because a number of replicas is outside the scaling bounds. `ungrantable`: a 422 because a version needs a capability the sandbox cannot grant (with `capabilities`). `unauthenticated`: every 401, there is no valid session or token. `forbidden`: a 403 because the caller lacks the role the operation needs, or a rule other than a role refuses it; `detail` says which. Of trace mode: `expired`: a 410 because the instance's history no longer holds what was asked for. `instance-gone`: a 410 because the instance that held it is gone. `instance-unavailable`: a 503 because that instance could not be asked. `trace-timeout`: a 503 because it did not answer in time. `no-dry-run`: a 409 because a replay came without the hash of a matching dry run. `incomplete`: a 422 because the message at the state is not whole and cannot be replayed. `not-hermetic`: a 422 because a flow needs capabilities the sandbox run does not grant (with `capabilities`).
             * @enum {string}
             */
            code?: "no-draft" | "stale-base" | "no-change" | "invalid-document" | "workbench-unavailable" | "workbench-timeout" | "singleton" | "out-of-bounds" | "ungrantable" | "unauthenticated" | "forbidden" | "expired" | "instance-gone" | "instance-unavailable" | "trace-timeout" | "no-dry-run" | "incomplete" | "not-hermetic";
            /** @description Only on a 422 that refuses a document; at most 200. */
            diagnostics?: components["schemas"]["Diagnostic"][];
            /** @description Only with `code: ungrantable`: the capabilities of the version that the sandbox cannot grant. With `code: not-hermetic`: those the flow needs, which a sandbox run does not grant. */
            capabilities?: components["schemas"]["Capability"][];
        };
        /** @enum {string} */
        DesiredState: "running" | "stopped";
        /**
         * @description What is observed, against what is desired.
         *     `stopped`: desired stopped and no runtime runs.
         *     `starting`: desired running; no instance is ready yet.
         *     `running`: desired running, at least one instance is ready, and none of the instances that should run has failed or stopped answering. While it scales up or rolls out, `replicas.ready` can be below `replicas.desired` and the state is still `running`. During a rollout, the ready instances of the version being replaced count, so an integration that keeps serving reads `running`; instances being removed after they were replaced do not count.
         *     `degraded`: desired running and it ran, but now an instance that was ready does not answer, is not ready, or a flow's source failed. `reason` says which.
         *     `failed`: desired running and the runtime exited or could not be started. `reason` says why. The Factory starts it again with a backoff; the state stays `failed` until an instance is ready.
         *     `stopping`: desired stopped and the runtime still drains.
         * @enum {string}
         */
        IntegrationState: "stopped" | "starting" | "running" | "degraded" | "failed" | "stopping";
        Counters: {
            /**
             * Format: int64
             * @description Messages processed to the end, also those an error route handled. Cumulative; never goes down. For an integration: for each version that ran, what that version's entry flows counted while it ran (all its flows when it has no entry flow), summed over the versions, so that a message that crosses several flows counts once. After a deploy that changes which flows are entry flows, this can differ from the sum of the flows marked `entry` in the detail, which are those of the deployed version. The per-minute buckets of `/stats` follow the same rule, minute by minute.
             */
            processed: number;
            /**
             * Format: int64
             * @description Messages that failed. Cumulative; never goes down.
             */
            failed: number;
            /**
             * Format: int64
             * @description Messages in progress now. Zero when no runtime runs.
             */
            inFlight: number;
        };
        Replicas: {
            /** @description How many instances should run now; 0 when the desired state is stopped. */
            desired: number;
            ready: number;
            /** @description How many instances run when it runs, kept across Stop and Play; what `scale` sets. */
            wanted: number;
        };
        /** @description What a tile shows. */
        IntegrationSummary: {
            id: components["schemas"]["IntegrationId"];
            name: string;
            desiredState: components["schemas"]["DesiredState"];
            state: components["schemas"]["IntegrationState"];
            /** @description One line on why the state is `degraded` or `failed`; absent otherwise. At most 300 characters. It may quote a runtime's error, which is data, never markup. */
            reason?: string;
            /** @description The number of the version that is deployed. */
            version: number;
            /** @description The number of the newest version; equal to `version` when the newest is deployed. */
            latestVersion: number;
            /** @description Whether the integration has a draft. */
            hasDraft: boolean;
            replicas: components["schemas"]["Replicas"];
            scaling: components["schemas"]["Scaling"];
            /** @description The current rollout or, once it ended, the last one, whatever its phase, until the next deploy replaces it. Absent only when no version was ever deployed while the integration ran. */
            rollout?: components["schemas"]["Rollout"];
            counters: components["schemas"]["Counters"];
            /**
             * Format: date-time
             * @description When a message last completed; absent when never.
             */
            lastProcessedAt?: string;
            /**
             * Format: date-time
             * @description When a message last failed; absent when never.
             */
            lastFailedAt?: string;
            /**
             * Format: date-time
             * @description When anything in this summary last changed.
             */
            updatedAt: string;
        };
        /**
         * @description The state of a flow in the runtime, or `unknown` when no runtime answers for it.
         * @enum {string}
         */
        FlowState: "started" | "paused" | "stopped" | "unknown";
        FlowSummary: {
            id: string;
            /** @description Whether the flow is an entry flow of the deployed version: its source takes messages from outside the integration, not from another of its flows. A flow the deployed version does not have (an older version had it) is not an entry flow. */
            entry: boolean;
            state: components["schemas"]["FlowState"];
            /** @description The state of the flow's source as the runtime reports it: starting, ready, running, completed, failed or cancelled. Absent when no runtime answers. */
            source?: string;
            counters: components["schemas"]["Counters"];
            /** Format: date-time */
            lastProcessedAt?: string;
            /** Format: date-time */
            lastFailedAt?: string;
            /** @description Since the runtime instance started; absent before the first message. */
            meanDurationMs?: number;
            maxDurationMs?: number;
            lastDurationMs?: number;
        };
        /** @enum {string} */
        InstanceState: "starting" | "ready" | "unready" | "unreachable" | "exited";
        /** @description One runtime instance of the integration: a process with the process orchestrator, a pod in Kubernetes. */
        Instance: {
            /** @description Stable for the life of the instance; a pod's name in Kubernetes. */
            id: string;
            /** @description The version this instance runs; during a rollout, instances of two versions can be listed. */
            version?: number;
            /** @description Where it runs, when the orchestrator knows (a Kubernetes node). */
            node?: string;
            state: components["schemas"]["InstanceState"];
            /** Format: date-time */
            startedAt?: string;
            /** @description How often the Factory started this instance again after it exited. */
            restarts: number;
            /** @description Why it is unready, unreachable or exited. At most 300 characters. */
            reason?: string;
        };
        IntegrationDetail: components["schemas"]["IntegrationSummary"] & {
            tracing: components["schemas"]["Tracing"];
            /** @description Sorted by id. Every flow a runtime ever reported for the deployed version, with cumulative counts. */
            flows: components["schemas"]["FlowSummary"][];
            instances: components["schemas"]["Instance"][];
            /** Format: date-time */
            createdAt: string;
            /** @description What the deployed version's runtimes may touch: the capabilities of its manifest, one per kind and target, without `flow` and `step` (a grant holds for the whole runtime), sorted by kind, then target. Empty when it touches nothing outside its process. During a rollout, the instances of the version being replaced keep that version's grants. */
            grants: components["schemas"]["Capability"][];
            /**
             * @description Always true: every runtime runs in DIF's sandbox with `grants` and nothing more. A field, so that a client can show it, and a later contract can tell apart a runtime that is not.
             * @enum {boolean}
             */
            sandboxed: true;
        };
        IntegrationList: {
            integrations: components["schemas"]["IntegrationSummary"][];
        };
        CreateIntegration: {
            /** @description Optional. Derived from the name when absent. */
            id?: components["schemas"]["IntegrationId"];
            name: string;
            /** @description One DIL document: DIL text, JSON, YAML or XML. At most 512 KiB. */
            source: string;
        };
        StatsBucket: {
            /**
             * Format: date-time
             * @description The start of the minute.
             */
            start: string;
            /**
             * Format: int64
             * @description Messages that completed in this minute.
             */
            processed: number;
            /** Format: int64 */
            failed: number;
            /**
             * Format: int64
             * @description The most messages seen in flight at once in this minute.
             */
            inFlightMax: number;
        };
        StatsSeries: {
            /** @enum {integer} */
            bucketSeconds: 60;
            buckets: components["schemas"]["StatsBucket"][];
        };
        /** @description Data of the event `fleet.snapshot`. */
        FleetSnapshot: {
            /** Format: date-time */
            at: string;
            integrations: components["schemas"]["IntegrationSummary"][];
        };
        /** @description Data of the event `fleet.delta`. `changed` holds whole summaries, to replace the ones a client has (or add them); `removed` holds ids. */
        FleetDelta: {
            /** Format: date-time */
            at: string;
            changed: components["schemas"]["IntegrationSummary"][];
            removed: components["schemas"]["IntegrationId"][];
        };
        /** @description Data of the event `ping`. */
        Ping: {
            /** Format: date-time */
            at: string;
        };
        /**
         * @description A version number (`1`, `2`, ...) or `draft`.
         * @example 3
         */
        Revision: string;
        /** @description A scalar value of an option: what the catalog describes and what an edit sets. */
        Scalar: string | number | boolean;
        /** @description The value of an option as written in a document: any JSON value. Almost always a Scalar. A few steps take a list or an object (such as `forwardHeaders` written as a list, or a `rules` list); the catalog describes those options as strings, and DIF accepts both forms. A client shows a list or an object as JSON text and does not edit it through a form in this slice; it can still be changed in the source. */
        OptionValue: unknown;
        /** @description One problem the validation found. `flow`, `step` and `option` say where in the structure, when the problem is there; `line`, `col` and `length` say where in the source the diagnostic was made from (for an edited draft: in its printed source), when known. */
        Diagnostic: {
            /** @enum {string} */
            severity: "error" | "warning";
            /** @description A diagnostic code of DIF, such as `unknown-option`. */
            code: string;
            /** @description Plain text. It may quote the document; render it as text, never as markup. */
            message: string;
            flow?: string;
            step?: string;
            option?: string;
            line?: number;
            col?: number;
            length?: number;
        };
        Validation: {
            /** @description True when the document parses and no diagnostic has severity `error`. */
            valid: boolean;
            /** @description One line on why the document is not valid, when no diagnostic says it (a syntax error, a document with no flow). Plain text. */
            error?: string;
            /** @description At most 200. */
            diagnostics: components["schemas"]["Diagnostic"][];
            /** Format: date-time */
            checkedAt: string;
        };
        /** @enum {string} */
        StepKind: "source" | "action" | "router" | "sink" | "error";
        /** @description A link from this step to another step of the same flow. `kind` is `next` for a plain link, `branch` for an outbound link of a router (with its rule and condition), `error` for the link from an error handler to the first step of its route, `compensate` for the link from a step to the first step of its compensation route. */
        StepLink: {
            /** @description The id of the step the link leads to. */
            target: string;
            /** @enum {string} */
            kind: "next" | "branch" | "error" | "compensate";
            /** @description The rule of a branch, such as `when`, `otherwise`, `split`. */
            rule?: string;
            language?: string;
            expression?: string;
            /** @description The declared format of the body that crosses the link, when declared. */
            format?: string;
        };
        StepNode: {
            id: string;
            kind: components["schemas"]["StepKind"];
            /** @description The step of the catalog this step uses: the scheme of its URI, such as `setbody`, `queue` or `https`. `failedexchange` for an error handler. */
            function: string;
            /** @description The kind under which `function` is in the catalog, whose options describe this step's options. Usually `kind`; for a sink whose step has no sink of its own (a `queue` sink), `action`. Absent when the catalog has no such step (an error handler). */
            catalogKind?: string;
            /** @description The URI as written, such as `queue:review` or `setbody`. */
            uri: string;
            /** @description The options as written in the document. Almost always scalars; a few steps take a list or an object (see OptionValue). */
            options: {
                [key: string]: components["schemas"]["OptionValue"];
            };
            /** @description Outbound links, in the order of the document. */
            links: components["schemas"]["StepLink"][];
            /** @description For an error handler that catches the failures of one step (`catch`), the id of that step. */
            errorStep?: string;
        };
        FlowNode: {
            id: string;
            name?: string;
            /** @description The id of the flow's source step. */
            source?: string;
            /** @description Whether the flow takes messages from outside the integration. A flow is not an entry flow when the step of its source is one of `queue`, `topic`, `flowlink`, `subscribe`, `service`, `reply` or `event`. */
            entry: boolean;
            /** @description The flow's options as written (`concurrency`, `history`, ...). */
            options?: {
                [key: string]: components["schemas"]["OptionValue"];
            };
            /** @description Every step of the flow, error handlers and their routes included, in the order of the document. */
            steps: components["schemas"]["StepNode"][];
        };
        /** @description A message path between two flows of the integration: a step of `from` sends to the flow `to`, through a queue, a topic, a flow link or another channel (`kind`, as DIF names it). */
        FlowLink: {
            from: string;
            /** @description The id of the step in `from` that sends. */
            step: string;
            to: string;
            /** @example queue */
            kind: string;
        };
        /** @description The structure of a document. Derived from it by the Factory; the same document always gives the same graph. */
        Graph: {
            /** @description In the order of the document. */
            flows: components["schemas"]["FlowNode"][];
            links: components["schemas"]["FlowLink"][];
        };
        VersionSummary: {
            number: number;
            /** Format: date-time */
            createdAt: string;
            /**
             * @description What made it. `human`, a person through the API (create, save); `ai`, a tool: the assistant in a conversation, or a client of the MCP endpoint.
             * @enum {string}
             */
            author: "human" | "ai";
            /** @description On whose behalf it was made, as for notes. For `human`, the user who created or saved it; for `ai`, the owner of the assistant's conversation, or the user of the MCP client's token. Were the sentinel ever to make one (it has no tool that does), it would be `{id: sentinel, name: sentinel}`, as its notes have `by: sentinel`. `local` in `open` mode, and for every version made before slice 6. */
            by: components["schemas"]["UserRef"];
            /** @description What the author said about it, when anything. */
            message?: string;
            flowCount: number;
            /** @description Of the source, hexadecimal. */
            sha256: string;
            /** @description Whether this is the deployed version. */
            deployed: boolean;
        };
        VersionDetail: components["schemas"]["VersionSummary"] & {
            /** @description The document as it was given or produced, in its own format. */
            source: string;
            /** @description The document printed as DIL text by DIF. Diffs compare this. */
            canonical: string;
            graph: components["schemas"]["Graph"];
            /** @description The version's manifest, as DIF's validation reports it: per flow and step, what it may touch outside its process. What a deploy grants (deduplicated per kind and target, as `IntegrationDetail.grants`). Derived with the canonical forms and stored; for a version made before slice 6 it is derived when first read, which can answer 503 as the canonical forms can. */
            capabilities: components["schemas"]["Capability"][];
            /** @description Of `capabilities`, those the sandbox cannot grant (a target known only per message); empty when none. When it is not empty, deploy and Play of this version answer 422 with `code: ungrantable`, so a client can say so before either. */
            ungrantable: components["schemas"]["Capability"][];
        };
        VersionList: {
            versions: components["schemas"]["VersionSummary"][];
        };
        /** @description What something is about: the integration (no flow, no step), a flow of it (`flow`), or a step of a flow (`flow` and `step`). */
        Target: {
            flow?: string;
            step?: string;
        };
        /** @description How a step differs from the step with the same id in the same flow of the other graph. */
        StepChange: {
            flow: string;
            step: string;
            /** @enum {string} */
            change: "added" | "removed" | "changed";
            /** @description For `changed`, the names of the options that were set, changed or removed, sorted. */
            options?: string[];
            /** @description For `changed`, true when something other than options changed (its URI, kind or links). */
            other?: boolean;
        };
        /** @description What differs between two graphs, by identity: a flow is the same flow when it has the same id, a step when it has the same id in the same flow. The steps of an added or removed flow are not listed one by one. */
        Changes: {
            flowsAdded: string[];
            flowsRemoved: string[];
            /** @description Flows present in both whose name, options or steps differ. */
            flowsChanged: string[];
            steps: components["schemas"]["StepChange"][];
        };
        Draft: {
            /** @description The version the draft was made from. */
            baseVersion: number;
            /** @description The draft's document. After an edit, its canonical DIL text. */
            source: string;
            validation: components["schemas"]["Validation"];
            /** @description Absent when the source does not parse. */
            graph?: components["schemas"]["Graph"];
            /** @description Against the base version; absent when there is no graph. */
            changes?: components["schemas"]["Changes"];
            /** @description The draft's manifest, as for a version (`VersionDetail.capabilities`). Present when `validation.valid` is true, absent otherwise. */
            capabilities?: components["schemas"]["Capability"][];
            /** @description Of `capabilities`, those the sandbox cannot grant; empty when none. Present when `validation.valid` is true, absent otherwise. The draft can still be saved; its version cannot be deployed or played until they are gone. */
            ungrantable?: components["schemas"]["Capability"][];
            /** Format: date-time */
            updatedAt: string;
        };
        PutDraft: {
            /** @description Only when there is no draft yet: the version it is based on. Default, the latest version. Ignored when a draft exists. */
            baseVersion?: number;
            /** @description One DIL document, DIL text, JSON, YAML or XML. At most 512 KiB. Larger is refused with 413. */
            source: string;
        };
        SetOption: {
            /**
             * @description discriminator enum property added by openapi-typescript
             * @enum {string}
             */
            op: "setOption";
            flow: string;
            step: string;
            option: string;
            value: components["schemas"]["Scalar"];
        };
        /** @description Removes an option, so that its default applies. Removing an option the step does not set changes nothing. */
        RemoveOption: {
            /**
             * @description discriminator enum property added by openapi-typescript
             * @enum {string}
             */
            op: "removeOption";
            flow: string;
            step: string;
            option: string;
        };
        Edit: components["schemas"]["SetOption"] | components["schemas"]["RemoveOption"];
        EditRequest: {
            /** @description Only when there is no draft yet; default, the latest version. */
            baseVersion?: number;
            edits: components["schemas"]["Edit"][];
        };
        SaveDraft: {
            message?: string;
        };
        DeployRequest: {
            version: number;
        };
        DiffLine: {
            /** @enum {string} */
            op: "equal" | "add" | "remove";
            /** @description The line without its line break. */
            text: string;
            /** @description Its number in `from`; absent for `add`. */
            oldLine?: number;
            /** @description Its number in `to`; absent for `remove`. */
            newLine?: number;
        };
        Diff: {
            from: components["schemas"]["Revision"];
            to: components["schemas"]["Revision"];
            /** @description From `GET /diff`: every line of both canonical texts, in order; a client folds long runs of `equal` itself. Every line is `equal` when both are equal. In a change request's review: only the changed lines with at most 3 `equal` lines of context around each run, at most 2000 lines in all (`truncated` when cut). */
            lines: components["schemas"]["DiffLine"][];
            /** @description Lines added in all, also when `lines` is cut. */
            added: number;
            /** @description Lines removed in all, also when `lines` is cut. */
            removed: number;
            /** @description True when `lines` was cut at its limit. */
            truncated?: boolean;
            /** @description Absent when one of the two does not parse. */
            changes?: components["schemas"]["Changes"];
        };
        Note: {
            target: components["schemas"]["Target"];
            /** @description Markdown as written. A client shows it as text in this slice; it never renders it as HTML without sanitising. */
            markdown: string;
            /**
             * @description `human`, written by a person through the API; `ai`, written by a tool: the assistant in a conversation, a client of the MCP endpoint, or the sentinel.
             * @enum {string}
             */
            author: "human" | "ai";
            /** @description On whose behalf, for people: the user's name (the owner of the assistant's conversation, the user of the MCP client's token), or `sentinel`. `local` in `open` mode, and for every note written before slice 6. Plain text. */
            by: string;
            /** Format: date-time */
            updatedAt: string;
        };
        NoteList: {
            notes: components["schemas"]["Note"][];
        };
        PutNote: {
            target: components["schemas"]["Target"];
            markdown: string;
        };
        CatalogItem: {
            name: string;
            /** @enum {string} */
            kind: "source" | "action" | "router" | "sink";
            /** @enum {string} */
            tier: "core" | "extended";
            /** @description The enterprise integration pattern it implements, when one. */
            pattern?: string;
            description: string;
        };
        CatalogList: {
            steps: components["schemas"]["CatalogItem"][];
        };
        OptionSpec: {
            name: string;
            /** @enum {string} */
            type: "string" | "integer" | "number" | "boolean";
            title?: string;
            description: string;
            default?: components["schemas"]["Scalar"];
            enum?: components["schemas"]["Scalar"][];
            minimum?: number;
            required?: boolean;
        };
        CatalogExample: {
            title: string;
            dil: string;
        };
        CatalogStep: {
            name: string;
            /** @enum {string} */
            kind: "source" | "action" | "router" | "sink";
            title?: string;
            /** @enum {string} */
            tier: "core" | "extended";
            description: string;
            options: components["schemas"]["OptionSpec"][];
            examples?: components["schemas"]["CatalogExample"][];
        };
        CatalogEntry: {
            name: string;
            /** @description One per kind the step has. */
            steps: components["schemas"]["CatalogStep"][];
        };
        AssistantStatus: {
            available: boolean;
            /** @description The model the assistant uses, such as `claude-opus-5-5`. */
            model?: string;
            /** @description When not available, why, and what to do about it. Plain text. */
            reason?: string;
        };
        ChatSession: {
            id: string;
            /**
             * @description `user`: a conversation of its `owner` with the assistant; only the owner writes to it. `sentinel`: a run of the sentinel, owned by no user, readable by every viewer, written to by no one.
             * @enum {string}
             */
            kind: "user" | "sentinel";
            /** @description Whose conversation it is; absent for a sentinel run. Conversations made before slice 6 belong to `local`. */
            owner?: components["schemas"]["UserRef"];
            /** @description The start of the first message of the user, at most 80 characters; empty before it. For a sentinel run, "Sentinel" and the time it started. */
            title: string;
            /** Format: date-time */
            createdAt: string;
            /** Format: date-time */
            updatedAt: string;
            /** @description Whether a turn of the assistant is running now. */
            running: boolean;
            /** @description Input plus output tokens the conversation used so far. */
            tokensUsed: number;
            /** @description The most it may use. A message sent beyond it is refused with 429. */
            tokenBudget: number;
            /** @description Only in a `chat.updated` event, true when the conversation was deleted. */
            deleted?: boolean;
        };
        ChatSessionList: {
            sessions: components["schemas"]["ChatSession"][];
        };
        /**
         * @description `read` looks and changes nothing. `ui` changes only what this user's page shows. `draft` changes drafts, versions that are not deployed, notes, or creates a stopped integration: nothing that runs. `mutate` would change what runs, and is never executed by the assistant: it proposes a change request a human approves or rejects.
         * @enum {string}
         */
        ToolTier: "read" | "ui" | "draft" | "mutate";
        /** @description A call of a tool by the assistant. While it runs (in `tool.start`) it has no `ok`, `error` or `durationMs`; once done it has `ok`. */
        ToolCall: {
            id: string;
            name: string;
            tier: components["schemas"]["ToolTier"];
            /** @description One line saying what the call did, for people, such as "Validated orders (draft), 1 error". Plain text. */
            summary: string;
            ok?: boolean;
            /** @description One line, when not ok. Plain text. */
            error?: string;
            durationMs?: number;
            /** @description The change request the call proposed, for a `mutate` tool. */
            changeId?: string;
        };
        /** @description What the user is looking at when they send a message, so that "this flow" means something. */
        ChatContext: {
            /** @description The path of the page, such as `/i/orders/f/fulfil`. */
            route?: string;
            integration?: components["schemas"]["IntegrationId"];
            flow?: string;
            step?: string;
            filter?: components["schemas"]["TileFilter"];
        };
        TileFilter: {
            /** @description Free text over name and id. */
            query?: string;
            states?: components["schemas"]["IntegrationState"][];
        };
        /** @description A message of the conversation. `user` is what the user sent; `assistant` is one turn of the assistant (its text and the tools it called); `note` is what the Factory told the conversation by itself, such as the outcome of a change request, or, as the first message of a sentinel run, what the sentinel found. `share` is a payload the user shared with the assistant (`share`; `text` names it, such as "Shared the input of orders/fulfil/charge"). */
        ChatMessage: {
            id: string;
            /** @enum {string} */
            role: "user" | "assistant" | "note" | "share";
            /** Format: date-time */
            createdAt: string;
            /** @description For the assistant: Markdown. A client renders it without raw HTML (escaped), or as plain text. It may quote untrusted text from runtimes and documents. */
            text: string;
            context?: components["schemas"]["ChatContext"];
            toolCalls?: components["schemas"]["ToolCall"][];
            stopReason?: components["schemas"]["StopReason"];
            /** @description For an assistant message whose turn ended with `stopReason` `error`, one line on what failed. Plain text. */
            error?: string;
            share?: components["schemas"]["PayloadShare"];
        };
        ChatSessionDetail: components["schemas"]["ChatSession"] & {
            messages: components["schemas"]["ChatMessage"][];
        };
        SendChatMessage: {
            text: string;
            context?: components["schemas"]["ChatContext"];
        };
        /**
         * @description Why a turn ended: `end` (the assistant finished), `budget` (the conversation's token budget ran out), `limit` (too many tool calls in one turn), `refusal` (the model declined), `error` (something failed; the event says what).
         * @enum {string}
         */
        StopReason: "end" | "budget" | "limit" | "refusal" | "error";
        /** @description Something the assistant asks this user's page to show. `filterTiles` sets the tile filter (`filter`; an empty filter clears it). `open` goes to an integration, a flow or a step (`integration`, and optionally `flow` and `step`), on the main view's canvas. A client applies it as the user would, through the same state. */
        UiDirective: {
            /** @enum {string} */
            action: "filterTiles" | "open";
            filter?: components["schemas"]["TileFilter"];
            integration?: components["schemas"]["IntegrationId"];
            flow?: string;
            step?: string;
        };
        /** @description The data of an event of a turn's stream. Which fields are there depends on the event: `turn.start` has `messageId`; `text.delta` has `text` (to append to the assistant's message); `tool.start` has `tool` (without `ok`, `error`, `durationMs`); `tool.end` has `tool` (complete); `ui.directive` has `directive`; `change.created` has `change`; `turn.end` has `messageId`, `stopReason`, `error` when it is `error`, and `usage`. */
        ChatEvent: {
            /** Format: date-time */
            at: string;
            messageId?: string;
            text?: string;
            tool?: components["schemas"]["ToolCall"];
            directive?: components["schemas"]["UiDirective"];
            change?: components["schemas"]["ChangeRequest"];
            stopReason?: components["schemas"]["StopReason"];
            error?: string;
            usage?: components["schemas"]["Usage"];
        };
        Usage: {
            inputTokens: number;
            outputTokens: number;
        };
        /** @enum {string} */
        ChangeKind: "deploy" | "play" | "stop" | "scale" | "replay";
        /**
         * @description `pending` waits for a human. `executed` was approved and done. `failed` was approved and could not be done (`outcome` says why). `rejected` was rejected. `stale` was not done because the integration moved on before a human decided (its deployed version or desired state is no longer what the change assumed).
         * @enum {string}
         */
        ChangeStatus: "pending" | "executed" | "failed" | "rejected" | "stale";
        /** @description Something a program may touch outside its process, as DIF's validation reports it: `net.connect` (a host:port it connects to), `net.listen` (an address it listens on), `fs.read` and `fs.write` (a path), `env` (an environment variable). */
        Capability: {
            flow?: string;
            step?: string;
            /** @example net.connect */
            kind: string;
            /** @example api.example.com:443 */
            target: string;
        };
        TestResult: {
            name: string;
            flow?: string;
            passed: boolean;
            failures?: string[];
        };
        /** @description The outcome of the `test` blocks of the document, run in DIF's sandbox. `total` is 0 when it has none. */
        TestReport: {
            total: number;
            passed: number;
            failed: number;
            results: components["schemas"]["TestResult"][];
        };
        /** @description What a human needs to decide, made by the Factory when the change is proposed, not by the assistant. For a deploy: the version it would replace and the one it would deploy, the diff between them (absent when nothing is deployed yet or both are equal), the validation and tests of the new version, its capabilities, and those it has that the deployed version does not. For play: the state now, the deployed version (`toVersion`), its validation, its capabilities, and those it has that the version which ran last does not (all of them when no version of the integration has run yet). For stop: the state now. For scale: the state now, the replicas from and to, and the integration's `scaling` (its class and bounds). For replay: the state now and `dryRun`, the dry run made when it was proposed (an approval replays exactly what it planned, and is `failed` if the state can no longer be read). `validation` and `tests` are absent when they could not be made (the workbench refused or did not answer); a client says so rather than showing nothing. In the list of change requests and in `change.updated`, `diff` is left out to keep them small: read the change request itself for it. */
        ChangeReview: {
            state: components["schemas"]["IntegrationState"];
            fromVersion?: number;
            toVersion?: number;
            diff?: components["schemas"]["Diff"];
            validation?: components["schemas"]["Validation"];
            tests?: components["schemas"]["TestReport"];
            capabilities: components["schemas"]["Capability"][];
            capabilitiesAdded: components["schemas"]["Capability"][];
            fromReplicas?: number;
            toReplicas?: number;
            scaling?: components["schemas"]["Scaling"];
            dryRun?: components["schemas"]["ReplayItem"];
        };
        ChangeRequest: {
            id: string;
            integration: components["schemas"]["IntegrationId"];
            kind: components["schemas"]["ChangeKind"];
            /** @description For `deploy`, the version to deploy. */
            version?: number;
            /** @description For `scale`, the number of instances to run. */
            replicas?: number;
            replay?: components["schemas"]["ReplayChange"];
            status: components["schemas"]["ChangeStatus"];
            /** @description One line, made by the Factory, such as "Deploy orders v3 (replaces v2)". */
            title: string;
            /** @description Why it is proposed, in the words of whoever proposed it (the assistant, the sentinel, or the MCP client). Plain text, at most 2000 characters. */
            rationale?: string;
            /** @description A hash of what would be executed and of what it assumes (kind, integration, version, the deployed version and desired state at the time it was proposed). An approval must send it back. */
            payloadHash: string;
            review: components["schemas"]["ChangeReview"];
            /** @description The conversation that proposed it: the user's, or the sentinel run's. Absent for `requestedBy.kind: mcp`. */
            sessionId?: string;
            requestedBy: components["schemas"]["ChangeRequester"];
            /** Format: date-time */
            createdAt: string;
            /** Format: date-time */
            decidedAt?: string;
            /** @description The approver who approved or rejected it, or whose approval found it `stale`: present on every status but `pending`. `local` for decisions made before slice 6. */
            decidedBy?: components["schemas"]["UserRef"];
            /** @description One line on what happened after the decision. Plain text. */
            outcome?: string;
        };
        ChangeRequestList: {
            changes: components["schemas"]["ChangeRequest"][];
        };
        ApproveChange: {
            payloadHash: string;
        };
        RejectChange: {
            reason?: string;
        };
        /** @description How the integration may be scaled. Its class follows from the deployed version: `singleton` when a flow's source fires or polls by itself (`timer`, `quartz`, `repeater`, `counter`, `file`, `ftp`, `ftps`, `sftp`, `smb`, `imaps`, `googledrive`), since two instances would each fire or poll; `scalable` otherwise. A singleton is replaced on a deploy by stopping the old instance before the new one starts; a scalable integration is rolled one instance at a time. */
        Scaling: {
            /** @enum {string} */
            class: "singleton" | "scalable";
            /** @description For a singleton, which flow and step make it one, such as "flow intake, source tick (timer)". */
            reason?: string;
            /** @description Default 1. */
            minReplicas: number;
            /** @description Default 1 for a singleton, 5 for a scalable integration. */
            maxReplicas: number;
            autoscale: components["schemas"]["Autoscale"];
            /** @description The last step the autoscaler took; absent when it never took one. Kept when autoscaling is turned off. */
            lastAutoscale?: components["schemas"]["AutoscaleStep"];
        };
        /** @description A deploy as it reaches the instances. `progressing`: instances of the new version are starting or replacing those of the old one. `complete`: every instance runs the new version and is ready. `reverted`: the new version did not become ready within the rollout deadline (or its instances kept failing), and the Factory deployed `fromVersion` again; `reason` says why. `failed`: it did not complete and there was nothing to go back to (a first version). While the integration is stopped, a `progressing` rollout waits, and its deadline starts again at Play. A version deployed while stopped gets its rollout at the next Play, from the version that ran last. `fromVersion` is always a version that was ready: a deploy made during a rollout keeps the `fromVersion` of the rollout it replaces. */
        Rollout: {
            fromVersion?: number;
            toVersion: number;
            /** @enum {string} */
            phase: "progressing" | "complete" | "reverted" | "failed";
            /** @description One line, for `reverted` and `failed`. Plain text; it may quote a runtime's error. */
            reason?: string;
            /** @description Instances that run `toVersion` now. */
            updated?: number;
            /** @description Of those, the ones that are ready. */
            ready?: number;
            /** Format: date-time */
            startedAt: string;
            /**
             * Format: date-time
             * @description When it completed, was reverted or failed; absent while progressing.
             */
            endedAt?: string;
        };
        ScaleRequest: {
            replicas: number;
        };
        ScalingRequest: {
            minReplicas: number;
            maxReplicas: number;
            /** @description Optional. When absent, autoscaling stays as it is. */
            autoscale?: components["schemas"]["AutoscaleSettings"];
        };
        /**
         * @description What a user may do. Each role includes those before it in this list. `viewer` reads. `operator` changes integrations and talks with the assistant. `approver` decides change requests. `admin` reads other users' conversations, manages other users' tokens, and sets the sentinel's schedule.
         * @enum {string}
         */
        Role: "viewer" | "operator" | "approver" | "admin";
        /** @description A set of roles, always complete (with every role a listed role includes) and in the order of Role. Empty when there is none. */
        Roles: components["schemas"]["Role"][];
        /** @description A user, as other objects name one. */
        UserRef: {
            /**
             * @description Stable. In `oidc` mode the issuer's `sub` claim; in `open` mode `local`.
             * @example local
             */
            id: string;
            /** @description For people. The issuer's `name` claim, else `preferred_username`, else `email`, else the id, as of the user's last sign-in. `local` in `open` mode. Plain text. */
            name: string;
        };
        User: components["schemas"]["UserRef"] & {
            /** @description The issuer's `email` claim, when it has one. */
            email?: string;
        };
        /** @description The answer of `GET /api/session`. */
        SessionInfo: {
            /** @description Whether the request has access to payloads (see "Roles"): never with a token; always for `local` in `open` mode; in `oidc` mode from `--oidc-payload-group`. */
            payloads: boolean;
            /**
             * @description `open`: nobody signs in (loopback only, no issuer). `oidc`: users sign in with the configured OpenID Connect issuer.
             * @enum {string}
             */
            mode: "open" | "oidc";
            /** @description Whether the request is a user's. In `open` mode, true (a request with an invalid token excepted). */
            authenticated: boolean;
            /** @description Absent when not authenticated. */
            user?: components["schemas"]["User"];
            /** @description The roles the request has: the session's, or with a token the token's (bounded by its user's). Empty when not authenticated. */
            roles: components["schemas"]["Roles"];
            /**
             * Format: date-time
             * @description When the session, or the token, ends; absent in `open` mode without a token.
             */
            expiresAt?: string;
        };
        /** @description A personal access token, without its value. */
        Token: {
            /** @description Names the token in URLs. Not a secret, and not the token. */
            id: string;
            /** @description What its user called it. Plain text. */
            name: string;
            user: components["schemas"]["UserRef"];
            roles: components["schemas"]["Roles"];
            /** Format: date-time */
            createdAt: string;
            /**
             * Format: date-time
             * @description After it, the token gets 401. It may be in the past for a token still listed.
             */
            expiresAt: string;
            /**
             * Format: date-time
             * @description When a request last carried it, to the minute; absent when never.
             */
            lastUsedAt?: string;
        };
        TokenList: {
            tokens: components["schemas"]["Token"][];
        };
        CreateToken: {
            name: string;
            /** @description Roles the caller has; the token gets them and every role they include. `[operator]` gives `[viewer, operator]`. */
            roles: components["schemas"]["Role"][];
            expiresInDays: number;
        };
        CreatedToken: components["schemas"]["Token"] & {
            /** @description The token's value, shown this once. Opaque: `aif_pat_` followed by at most 64 visible ASCII characters, so that a secret scanner can recognise it. Send it as `Authorization: Bearer <token>`. */
            token: string;
        };
        /** @description Who proposed a change. `assistant`: the assistant, in a conversation of `user`. `sentinel`: a run of the sentinel; no `user`. `mcp`: a client of the MCP endpoint, with a token of `user`. Change requests made before slice 6 read `{kind: assistant, user: local}`. */
        ChangeRequester: {
            /** @enum {string} */
            kind: "assistant" | "sentinel" | "mcp";
            user?: components["schemas"]["UserRef"];
        };
        /** @description Autoscaling of a scalable integration, between `minReplicas` and `maxReplicas`, to keep the messages in flight per ready instance near `targetInFlight`. While it is enabled, the integration's state is `running` and no rollout is progressing, the Factory looks every 15 seconds at the integration's messages in flight (the mean of its polls over the last 60 seconds) and computes the instances needed: in flight divided by the target, rounded up, within the bounds. When that is more than `replicas.wanted`, it scales up to it at once; when it is fewer, and has been fewer for a whole cooldown, it scales down to it. It takes at most one step per `cooldownSeconds`, counted from the last change of `wanted`, whoever made it. A step sets `wanted` as a scale does, without turning autoscaling off, and is recorded in `lastAutoscale`. A singleton cannot enable it (409 with `code: singleton`). */
        AutoscaleSettings: {
            /** @description Default false. */
            enabled: boolean;
            /** @description Messages in flight per ready instance to keep near. Default 10. */
            targetInFlight: number;
            /** @description The least time between two steps. Default 60. */
            cooldownSeconds: number;
        };
        Autoscale: components["schemas"]["AutoscaleSettings"] & {
            /** @description Present when the Factory turned autoscaling off, rather than a PUT of `/scaling`, until it is enabled again. */
            disabled?: components["schemas"]["AutoscaleDisabled"];
        };
        /** @description Why autoscaling is off although nobody set it off. `scale`: a person scaled the integration while it was on (with `POST /scale`, or by approving a change request of kind `scale`), and `by` is that person; the number they chose stays. `singleton`: a deployed version made the integration a singleton. */
        AutoscaleDisabled: {
            /** Format: date-time */
            at: string;
            /** @enum {string} */
            cause: "scale" | "singleton";
            by?: components["schemas"]["UserRef"];
        };
        /** @description A step of the autoscaler. */
        AutoscaleStep: {
            /** Format: date-time */
            at: string;
            /** @description `replicas.wanted` before the step. */
            from: number;
            /** @description `replicas.wanted` after it. */
            to: number;
            /** @description One line, made by the Factory, such as "in flight 87 over 3 ready instances, target 10". Plain text. */
            reason: string;
        };
        SentinelSettings: {
            enabled: boolean;
            intervalMinutes: number;
        };
        /** @description The sentinel's settings and what it did last. */
        SentinelStatus: {
            /** @description Whether it runs on its schedule. Default false. */
            enabled: boolean;
            /** @description Default 15. */
            intervalMinutes: number;
            /** @description Whether a run is running now. */
            running: boolean;
            /**
             * Format: date-time
             * @description When the last run started; absent before the first.
             */
            lastRunAt?: string;
            /**
             * Format: date-time
             * @description When the next scheduled run starts; absent while it is off.
             */
            nextRunAt?: string;
            /** @description What the last run that ended did; absent before the first. */
            lastOutcome?: components["schemas"]["SentinelOutcome"];
            /** @description The conversation of the latest run that made one (a run that is `idle` or `unavailable` makes none); absent when no run made one, or after it was deleted. */
            sessionId?: string;
        };
        /** @description What a run did. `triaged`: it looked at the integrations it found, with the model. `idle`: it found none, and did not call the model. `unavailable`: it found some, but the assistant cannot answer (no credentials for the model, or its API cannot be reached); `detail` says which. `failed`: the run ended with an error, which `detail` names. */
        SentinelOutcome: {
            /** @enum {string} */
            result: "triaged" | "idle" | "unavailable" | "failed";
            /** @description One line, for `unavailable` and `failed`. Plain text. */
            detail?: string;
            /** @description The integrations it found failing, degraded or backed up. */
            integrations: components["schemas"]["IntegrationId"][];
            /** @description How many notes it wrote. */
            notes: number;
            /** @description The ids of the change requests it proposed. */
            changes: string[];
        };
        /** @description One JSON-RPC 2.0 message of MCP: a request (`id`, `method`, `params`), a notification (`method`, `params`, no `id`), or a response (`id` and `result` or `error`). Not modelled further: the methods and their results are MCP's, in the revision 2026-07-28. */
        McpMessage: {
            /** @enum {string} */
            jsonrpc: "2.0";
            id?: string | number;
            /** @example tools/call */
            method?: string;
            params?: {
                [key: string]: unknown;
            };
            result?: {
                [key: string]: unknown;
            };
            error?: {
                /** @example -32602 */
                code: number;
                message: string;
                data?: unknown;
            };
        } & {
            [key: string]: unknown;
        };
        /**
         * @description What the integration's runtimes record in DIF's message history. `off`: nothing. `marked`: only flows that say `history: true`. `all`: every flow that does not say `history: false`.
         * @enum {string}
         */
        TracingProfile: "off" | "marked" | "all";
        /** @description The integration's trace profile and how far back each instance's history goes. Every instance keeps its own history, bounded by `maxBytes` and `retentionMs`; it dies with the instance (a pod's `emptyDir`; a process's directory when the Factory stops it). A value larger than `maxValueBytes` is recorded as omitted, and a message with an omitted value cannot be replayed. */
        Tracing: {
            profile: components["schemas"]["TracingProfile"];
            /** @description Per instance. 536870912 (512 MiB). */
            maxBytes: number;
            /** @description 86400000 (24 hours). */
            retentionMs: number;
            /** @description 262144 (256 KiB). */
            maxValueBytes: number;
            instances: components["schemas"]["TracingInstance"][];
        };
        TracingInstance: {
            instance: string;
            /**
             * Format: date-time
             * @description When the oldest part of its history began; absent when it records nothing or does not say.
             */
            oldest?: string;
            /** @description The size of its history now. */
            bytes: number;
            /** @description A write error stopped its recording (DIF stops recording for good until the instance restarts). */
            failed: boolean;
        };
        TracingRequest: {
            profile: components["schemas"]["TracingProfile"];
        };
        /**
         * @description How an execution ended, from DIF's `exchange.*` transition: `completed`, `handled` (a step failed and an error route handled it), `failed`, `rolled_back`, `rollback_failed`.
         * @enum {string}
         */
        TraceStatus: "completed" | "handled" | "failed" | "rolled_back" | "rollback_failed";
        /** @description One execution that ended. Never a header value or a body. */
        TraceSummary: {
            id: components["schemas"]["TraceIdValue"];
            /** @description The instance whose history holds it. */
            instance: string;
            /** @description The version the instance ran, when it is known. */
            version?: number;
            messageId: string;
            /** @description The flow the execution started in. */
            flow: string;
            status: components["schemas"]["TraceStatus"];
            /**
             * Format: date-time
             * @description When its first transition happened, when known.
             */
            startedAt?: string;
            /** Format: date-time */
            endedAt: string;
            /** @description From its first transition to its end, when `startedAt` is known. */
            durationMs?: number;
            /** @description For `failed` and `handled`, the step that failed, as `flow/step`. */
            failedAt?: string;
            /** @description For `failed` and `handled`, the error of the step that failed, at most 500 characters. Untrusted text from the runtime: a client shows it as plain text. */
            error?: string;
            /** @description True when the execution was started by a replay. */
            replayed?: boolean;
        };
        /** @description Opaque, URL-safe, at most 200 characters: names an execution on an instance. Valid while that instance lives and its history holds the execution. */
        TraceIdValue: string;
        TraceInstanceStatus: {
            instance: string;
            answered: boolean;
            /**
             * @description When not answered.
             * @enum {string}
             */
            reason?: "no-history" | "unreachable" | "timeout";
        };
        TraceList: {
            traces: components["schemas"]["TraceSummary"][];
            instances: components["schemas"]["TraceInstanceStatus"][];
            /** @description False when an instance that should record did not answer. */
            complete: boolean;
        };
        /** @description One state the message reached, as DIF's history logged it. Its `flow` and `step` are the ids of the graph, so a client lights the node. Never a header value or a body. */
        TraceTransition: {
            /** @description The state id, for `GET .../states/{stateId}` and for a replay. */
            state: string;
            /** @description The state it came from; absent for a message that came over a wire. */
            parent?: string;
            /** @description The state that began its execution. */
            exec?: string;
            flow: string;
            /** @description Absent for a transition of the exchange (`exchange.*`). */
            step?: string;
            /** @description The kind of step, as DIF says (`source`, `action`, `router`, `sink`, ...). */
            kind?: string;
            /** @description The step's function, such as `queue` or `setbody`. */
            scheme?: string;
            /** @description DIF's status of the transition, such as `received`, `completed`, `routed`, `failed`, `caught`, `replayed`, `exchange.failed`. */
            status: string;
            /**
             * Format: date-time
             * @description When the step started.
             */
            time: string;
            /** @description For `completed` and `failed`, how long the step took. */
            durationMs?: number;
            /** @description For `failed` and `caught`, at most 500 characters. Untrusted text from the runtime. */
            error?: string;
            /** @description For `routed`, the index of the link the router sent the message along. */
            link?: number;
            /** @description A state of a detached chain (an observer), which a client draws as a side branch. */
            detached?: boolean;
            /** @description For `gathered`, the states of the branches it combined. */
            joins?: string[];
        };
        Trace: {
            id: components["schemas"]["TraceIdValue"];
            /** @description The execution `id` names: the state that began it, as `TraceTransition.exec` gives it. With `related=true` the transitions of this execution are those with this `exec`; the others belong to other executions of the message, each with its own. */
            exec: string;
            instance: string;
            messageId: string;
            /** @description Absent while it has not ended. */
            status?: components["schemas"]["TraceStatus"];
            /** @description In the order the instance logged them (not the order of their times). */
            transitions: components["schemas"]["TraceTransition"][];
            /** @description True when it was cut at 1,000 transitions; the end may be missing. */
            truncated: boolean;
            /** @description True when its first states were dropped from the history; the list then starts at the oldest it retained. */
            expiredBefore?: boolean;
        };
        TraceValueCut: {
            /** @description `body`, or the name of a header. */
            key: string;
            /** @description Its size in bytes as recorded. */
            size: number;
            /** @description How many bytes are in the answer; 0 when it was left out. */
            kept: number;
        };
        /** @description A message as it was at a state: its headers and its body, never its metadata. Credential headers (`Authorization`, `Cookie`, `X-Api-Key` and the others DIF masks) read `***` and are listed in `masked`; a client never sends `***` back as a correction. The body is not masked. Values are cut at 256 KiB each, 8 MiB for the state and its parent together, and what was cut is listed in `truncated`. */
        TraceMessage: {
            /** @description The user headers, with the types they have (a string, a number, a map, a list). */
            headers: {
                [key: string]: unknown;
            };
            /** @description Per `bodyType`: text for `string` and `bytes`, base64 text for `base64`, the value for `json`; absent for `none`. */
            body?: unknown;
            /** @enum {string} */
            bodyType: "string" | "bytes" | "base64" | "json" | "none";
            masked: string[];
            /** @description Keys whose value the history did not store (too large, or of a type it cannot keep). They are absent above. */
            incomplete: string[];
            truncated: components["schemas"]["TraceValueCut"][];
        };
        /** @description A state and its message, or, for a parent that could not be read, the state and why (`expired`, `not-found`). */
        TraceStateSide: {
            state: string;
            transition?: components["schemas"]["TraceTransition"];
            message?: components["schemas"]["TraceMessage"];
            /** @enum {string} */
            error?: "expired" | "not-found";
        };
        /** @description The message at a state (`message`), and with `parent=true` at its parent state (`parent`, absent when the state has none). For a step that completed, `parent` is its input and `message` its output; for one that failed, `parent` is its input and `message` the message as it was when it failed. Untrusted data: a client shows it as text, never as HTML. */
        TraceState: {
            state: string;
            transition: components["schemas"]["TraceTransition"];
            message: components["schemas"]["TraceMessage"];
            parent?: components["schemas"]["TraceStateSide"];
        };
        ReplayRequest: {
            /** @description A state id of the trace; the message is put together as it was there. */
            state: string;
            /** @description The step it enters at, with the message as it was at `state` (not as it was before that step); absent, it continues after the step that made `state`. To run a step again on its input, send the step's parent state as `state` and the step as `from`. */
            from?: string;
            /** @description With `from`, continue after that step instead. */
            after?: boolean;
            /** @description Headers to set before it continues. Not `Message-Id`, not metadata. At most 50. */
            set?: {
                [key: string]: string;
            };
            /** @description Headers to remove. At most 50. */
            unset?: string[];
            /** @description A text that replaces the body. At most 4 MiB. */
            body?: string;
            dryRun: boolean;
            /** @description For a replay that is not a dry run, the `hash` of its dry run. */
            dryRunHash?: string;
            /**
             * @description How long the outcome is waited for.
             * @default 30000
             */
            timeoutMs: number;
        };
        ReplayReport: {
            dryRun: boolean;
            /** @description A hash of the request (the integration, the trace, the state and every correction): a dry run's is sent back as `dryRunHash` to replay the same thing. */
            hash: string;
            item: components["schemas"]["ReplayItem"];
        };
        /** @description What DIF planned for the message and, for a replay, what came of it. */
        ReplayItem: {
            messageId: string;
            flow: string;
            /** @description Where it enters the flow; with `after`, after this step. */
            step?: string;
            after?: boolean;
            /** @description The state it is put together from. */
            state?: string;
            warnings?: string[];
            /** @description Why it need not or must not be replayed. Plain text. */
            skipped?: string;
            /** @description Why it cannot be replayed, such as values the history did not store. Plain text. */
            error?: string;
            /**
             * @description For a replay. `pending` when it was not done within `timeoutMs`; it goes on.
             * @enum {string}
             */
            outcome?: "completed" | "handled" | "failed" | "pending";
            /** @description The state the message was in when the replay ended. */
            newState?: string;
            /** @description How many steps the replay ran. */
            steps?: number;
            /** @description For a replay that ran, the trace of the new execution. */
            traceId?: components["schemas"]["TraceIdValue"];
        };
        TraceGap: {
            instance: string;
            /**
             * @description `expired`: its history dropped executions before they were read. `replaced`: the instance is gone, or a new one whose history starts afresh. `behind`: the instance records faster than the stream can follow, and the stream skipped ahead.
             * @enum {string}
             */
            reason: "expired" | "replaced" | "behind";
        };
        SandboxRunRequest: {
            /** @description The version to run; absent, the draft (404 `no-draft` when there is none). */
            version?: number;
            flow: string;
            /** @description At most 50. */
            headers?: {
                [key: string]: string;
            };
            /** @description At most 1 MiB. */
            body?: string;
        };
        SandboxStep: {
            step: string;
            kind: string;
            scheme?: string;
            durationMs?: number;
            bodyBefore?: string;
            bodyAfter?: string;
            headersSet?: {
                [key: string]: unknown;
            };
            headersRemoved?: string[];
            error?: string;
        };
        /** @description A run in the workbench's sandbox, never in a runtime: labelled as such. Bodies are cut at 256 KiB each. */
        SandboxRun: {
            /** @enum {boolean} */
            sandbox: true;
            flow: string;
            /** @enum {string} */
            status: "ok" | "failed";
            durationMs?: number;
            /** @description The steps it went through, in order, as `kind:step`. */
            trail?: string[];
            output?: {
                headers?: {
                    [key: string]: unknown;
                };
                body?: string;
            };
            steps: components["schemas"]["SandboxStep"][];
            /** @description For `failed`, why. Plain text. */
            error?: string;
        };
        SharePayload: {
            integration: components["schemas"]["IntegrationId"];
            traceId: components["schemas"]["TraceIdValue"];
            state: string;
            /**
             * @description `state`: the message at the state (a step's output). `parent`: at its parent (the step's input).
             * @default state
             * @enum {string}
             */
            side: "state" | "parent";
        };
        /** @description What a `share` message of a conversation holds. `message` is in the answer only for a reader with access to payloads; anyone else who may read the conversation (an admin reading another user's) sees what was shared, not the message. */
        PayloadShare: {
            integration: components["schemas"]["IntegrationId"];
            traceId: components["schemas"]["TraceIdValue"];
            /** @description The state whose message was shared (the parent's, for `side` `parent`). */
            state: string;
            /**
             * @description `state`: a step's output. `parent`: a step's input.
             * @enum {string}
             */
            side: "state" | "parent";
            flow?: string;
            step?: string;
            message?: components["schemas"]["TraceMessage"];
        };
        /** @description For a change request of kind `replay`, what would be replayed. For a reader without access to payloads, the values of `set` read `***` (they may come from a payload): the names are shown, the values not. */
        ReplayChange: {
            traceId: components["schemas"]["TraceIdValue"];
            state: string;
            from?: string;
            after?: boolean;
            set?: {
                [key: string]: string;
            };
            unset?: string[];
        };
    };
    responses: {
        /** @description The request cannot be served; the body says why. */
        Problem: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/problem+json": components["schemas"]["Problem"];
            };
        };
        /** @description The document does not pass validation. The Problem carries the diagnostics. */
        Invalid: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/problem+json": components["schemas"]["Problem"];
            };
        };
        /** @description No valid session or token (`code: unauthenticated`): in `oidc` mode a request without either, and in both modes a request whose bearer token is unknown, expired or deleted. */
        Unauthenticated: {
            headers: {
                "WWW-Authenticate": components["headers"]["WWW-Authenticate"];
                [name: string]: unknown;
            };
            content: {
                "application/problem+json": components["schemas"]["Problem"];
            };
        };
        /** @description Authenticated, but not allowed (`code: forbidden`). `detail` names the role the operation needs, or the rule that refuses it (only the owner writes to a conversation; a decision or a new token needs a session, not a token). A 403 without a `code` is the guard of slice 1, which a client that follows the contract never meets. */
        Forbidden: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/problem+json": components["schemas"]["Problem"];
            };
        };
        /** @description The version needs a capability the sandbox cannot grant (`code: ungrantable`). `capabilities` lists those, and `detail` names them. */
        Ungrantable: {
            headers: {
                [name: string]: unknown;
            };
            content: {
                "application/problem+json": components["schemas"]["Problem"];
            };
        };
    };
    parameters: {
        IntegrationId: components["schemas"]["IntegrationId"];
        SessionId: string;
        ChangeId: string;
        VersionNumber: number;
        TokenId: string;
        /** @description A trace's `id`, as `GET /traces` gives it. */
        TraceId: components["schemas"]["TraceIdValue"];
        /** @description Whose. Absent, the caller's own. A user id, that user's: an admin only, unless it is the caller's own id. `*`, every user's: an admin only. Anyone else asking for another user's, or for everyone's, gets 403 `forbidden`. An id no user has gives an empty list. */
        UserFilter: string;
    };
    requestBodies: never;
    headers: {
        /** @description `Bearer realm="aif"`, with `error="invalid_token"` when the request carried a token that is unknown, expired or deleted. */
        "WWW-Authenticate": string;
    };
    pathItems: never;
}
export type $defs = Record<string, never>;
export interface operations {
    getHealth: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The Factory answers. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Health"];
                };
            };
        };
    };
    getSession: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The session. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SessionInfo"];
                };
            };
        };
    };
    listIntegrations: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The fleet. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IntegrationList"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    createIntegration: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateIntegration"];
            };
        };
        responses: {
            /** @description Created. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IntegrationDetail"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            /** @description An integration with that id exists. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            413: components["responses"]["Problem"];
            422: components["responses"]["Invalid"];
            503: components["responses"]["Problem"];
        };
    };
    getIntegration: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The integration. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IntegrationDetail"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    playIntegration: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Accepted. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IntegrationSummary"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            422: components["responses"]["Ungrantable"];
        };
    };
    stopIntegration: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Accepted. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IntegrationSummary"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    scaleIntegration: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ScaleRequest"];
            };
        };
        responses: {
            /** @description Accepted. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IntegrationSummary"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description The integration is a singleton. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    setScaling: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ScalingRequest"];
            };
        };
        responses: {
            /** @description The integration as it is now. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IntegrationSummary"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description The integration is a singleton. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    getIntegrationStats: {
        parameters: {
            query?: {
                /** @description One flow of the integration: its buckets instead of the integration's. A flow that no runtime ever reported answers zero buckets of the range, not 404. */
                flow?: string;
                /** @description How many minutes back from now. Default 60, at most 1440. */
                minutes?: number;
            };
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The buckets. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["StatsSeries"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    listVersions: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The versions. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionList"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    getVersion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
                version: components["parameters"]["VersionNumber"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The version. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionDetail"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description The version's canonical forms are not derived yet (a version made before slice 2) and the workbench cannot derive them now. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    getDraft: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The draft. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Draft"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            /** @description The integration does not exist, or has no draft (then with `code: no-draft`). */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The draft's base version is not derived yet and the workbench cannot derive it now. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    putDraft: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutDraft"];
            };
        };
        responses: {
            /** @description The draft as it is now. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Draft"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            413: components["responses"]["Problem"];
            503: components["responses"]["Problem"];
        };
    };
    discardDraft: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Discarded. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    editDraft: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["EditRequest"];
            };
        };
        responses: {
            /** @description The draft as it is now. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Draft"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description The draft does not parse, so there is no structure to edit. Fix its source with PUT first, or discard it. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            422: components["responses"]["Problem"];
            503: components["responses"]["Problem"];
        };
    };
    saveDraft: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SaveDraft"];
            };
        };
        responses: {
            /** @description The new version. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["VersionDetail"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            /** @description The integration does not exist, or has no draft. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The draft is not based on the latest version (another version was saved since it was made), or it does not differ from the version it is based on. `title` says which. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            422: components["responses"]["Invalid"];
            503: components["responses"]["Problem"];
        };
    };
    deployVersion: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["DeployRequest"];
            };
        };
        responses: {
            /** @description Accepted. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["IntegrationSummary"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            /** @description The integration or the version does not exist. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The version does not pass validation (`code: invalid-document`, with `diagnostics`), or it needs a capability the sandbox cannot grant (`code: ungrantable`, with `capabilities`). */
            422: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            503: components["responses"]["Problem"];
        };
    };
    getDiff: {
        parameters: {
            query: {
                /** @description A version number, or `draft`. */
                from: components["schemas"]["Revision"];
                /** @description A version number, or `draft`. */
                to: components["schemas"]["Revision"];
            };
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The difference. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Diff"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            /** @description The integration, a version, or the draft does not exist. */
            404: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description A version's canonical forms are not derived yet and the workbench cannot derive them now. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    listNotes: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The notes. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["NoteList"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    putNote: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["PutNote"];
            };
        };
        responses: {
            /** @description The note as stored. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Note"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    deleteNote: {
        parameters: {
            query?: {
                flow?: string;
                /** @description Needs `flow`. */
                step?: string;
            };
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    setTracing: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["TracingRequest"];
            };
        };
        responses: {
            /** @description The tracing as it is now. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Tracing"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    listTraces: {
        parameters: {
            query?: {
                flow?: string;
                /** @description Executions with a transition at this step (with `flow`, of that flow). */
                step?: string;
                status?: components["schemas"]["TraceStatus"];
                /** @description A `Message-Id`; every execution of that message. */
                message?: string;
                /** @description Only executions that ended at or after this time. */
                since?: string;
                limit?: number;
            };
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The executions. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceList"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    getTrace: {
        parameters: {
            query?: {
                /** @description True: every execution of the same message on the same instance (its replays, and the flows it reached by queues, topics and flow links), not only this one, still in log order. */
                related?: boolean;
            };
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
                /** @description A trace's `id`, as `GET /traces` gives it. */
                traceId: components["parameters"]["TraceId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The execution. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["Trace"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description The instance that held it is gone (`code: instance-gone`), or its history no longer holds it (`code: expired`). */
            410: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The instance could not be asked (`code: instance-unavailable`), or did not answer in time (`code: trace-timeout`; trying again may work). */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    getTraceState: {
        parameters: {
            query?: {
                parent?: boolean;
            };
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
                /** @description A trace's `id`, as `GET /traces` gives it. */
                traceId: components["parameters"]["TraceId"];
                /** @description A state id of a transition of the trace, as `TraceTransition.state` gives it. */
                stateId: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The message at the state. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TraceState"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description The instance is gone (`code: instance-gone`), or the state, or the snapshot it is built from, was dropped from its history (`code: expired`). */
            410: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description `code: instance-unavailable` or `trace-timeout`, as for the trace. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    replayTrace: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
                /** @description A trace's `id`, as `GET /traces` gives it. */
                traceId: components["parameters"]["TraceId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ReplayRequest"];
            };
        };
        responses: {
            /** @description What was planned and, for a replay, what came of it. A replay whose outcome took longer than `timeoutMs` reports `pending`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ReplayReport"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description No matching dry run (`code: no-dry-run`). */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description `code: instance-gone` or `expired`. */
            410: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description `code: incomplete`: the message at the state is not whole. */
            422: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description `code: instance-unavailable` or `trace-timeout`. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    streamTraceEvents: {
        parameters: {
            query?: {
                flow?: string;
                step?: string;
                status?: components["schemas"]["TraceStatus"];
            };
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The stream. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/event-stream": string;
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    runInSandbox: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                id: components["parameters"]["IntegrationId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SandboxRunRequest"];
            };
        };
        responses: {
            /** @description What happened, step by step. A flow that failed is still 200, with `status` `failed`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SandboxRun"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description `code: not-hermetic` (with `capabilities`), or `invalid-document` (with `diagnostics`). */
            422: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            503: components["responses"]["Problem"];
        };
    };
    listCatalog: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The catalog. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogList"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            503: components["responses"]["Problem"];
        };
    };
    getCatalogEntry: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                /** @description The name of a step, such as `setbody` or `queue`. */
                name: string;
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The step. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CatalogEntry"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            503: components["responses"]["Problem"];
        };
    };
    getAssistant: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The assistant's status. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["AssistantStatus"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    listChatSessions: {
        parameters: {
            query?: {
                kind?: "user" | "sentinel";
                /** @description Whose. Absent, the caller's own. A user id, that user's: an admin only, unless it is the caller's own id. `*`, every user's: an admin only. Anyone else asking for another user's, or for everyone's, gets 403 `forbidden`. An id no user has gives an empty list. */
                user?: components["parameters"]["UserFilter"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The conversations. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChatSessionList"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    createChatSession: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Created. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChatSession"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    getChatSession: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The conversation. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChatSessionDetail"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    deleteChatSession: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    sendChatMessage: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SendChatMessage"];
            };
        };
        responses: {
            /** @description The turn, as it happens. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/event-stream": string;
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description A turn of this conversation is still running. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The conversation used its token budget. */
            429: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description The assistant cannot answer (no credentials, or the model's API cannot be reached). */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    sharePayload: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                sessionId: components["parameters"]["SessionId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SharePayload"];
            };
        };
        responses: {
            /** @description The message that was added. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChatMessage"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description A turn of the assistant is running in the conversation. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description `code: instance-gone` or `expired`. */
            410: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
            /** @description `code: instance-unavailable` or `trace-timeout`. */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    listChangeRequests: {
        parameters: {
            query?: {
                status?: components["schemas"]["ChangeStatus"];
                integration?: components["schemas"]["IntegrationId"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The change requests. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChangeRequestList"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    getChangeRequest: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                changeId: components["parameters"]["ChangeId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The change request. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChangeRequest"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    approveChangeRequest: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                changeId: components["parameters"]["ChangeId"];
            };
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["ApproveChange"];
            };
        };
        responses: {
            /** @description Executed (or failed while executing; `status` says which). */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChangeRequest"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description Not pending any more, stale, or `payloadHash` does not match. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    rejectChangeRequest: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                changeId: components["parameters"]["ChangeId"];
            };
            cookie?: never;
        };
        requestBody?: {
            content: {
                "application/json": components["schemas"]["RejectChange"];
            };
        };
        responses: {
            /** @description Rejected. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["ChangeRequest"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
            /** @description Not pending any more. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    streamEvents: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The stream. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "text/event-stream": string;
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    listTokens: {
        parameters: {
            query?: {
                /** @description Whose. Absent, the caller's own. A user id, that user's: an admin only, unless it is the caller's own id. `*`, every user's: an admin only. Anyone else asking for another user's, or for everyone's, gets 403 `forbidden`. An id no user has gives an empty list. */
                user?: components["parameters"]["UserFilter"];
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The tokens. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["TokenList"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    createToken: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["CreateToken"];
            };
        };
        responses: {
            /** @description Created. The only answer that carries the token's value. */
            201: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["CreatedToken"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            /** @description The caller has 50 tokens already. */
            409: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    deleteToken: {
        parameters: {
            query?: never;
            header?: never;
            path: {
                tokenId: components["parameters"]["TokenId"];
            };
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Deleted. */
            204: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            404: components["responses"]["Problem"];
        };
    };
    getSentinel: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description The sentinel. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SentinelStatus"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    setSentinel: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["SentinelSettings"];
            };
        };
        responses: {
            /** @description The sentinel as it is now. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SentinelStatus"];
                };
            };
            400: components["responses"]["Problem"];
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
        };
    };
    runSentinel: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Accepted. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["SentinelStatus"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            /** @description The assistant cannot answer (no credentials for the model). */
            503: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/problem+json": components["schemas"]["Problem"];
                };
            };
        };
    };
    login: {
        parameters: {
            query?: {
                /** @description Where the browser goes after signing in: a path of this app, starting with one `/` (not `//`, no scheme, no host, no backslash), with its query if any. Anything else is ignored, and `/` is used. Default `/`. */
                redirect?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description To the issuer's authorization endpoint. */
            302: {
                headers: {
                    Location?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            404: components["responses"]["Problem"];
        };
    };
    loginCallback: {
        parameters: {
            query?: {
                code?: string;
                state?: string;
                /** @description Set by the issuer when it refused. */
                error?: string;
            };
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description To the path of the sign-in, with a session; or to `/?authError=<word>`, without one. */
            302: {
                headers: {
                    Location?: string;
                    /** @description The session cookie, when the sign-in succeeded. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            404: components["responses"]["Problem"];
        };
    };
    logout: {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        requestBody?: never;
        responses: {
            /** @description Signed out. */
            204: {
                headers: {
                    /** @description Clears `aif_session`. */
                    "Set-Cookie"?: string;
                    [name: string]: unknown;
                };
                content?: never;
            };
            503: components["responses"]["Problem"];
        };
    };
    mcp: {
        parameters: {
            query?: never;
            header?: {
                /** @description In the stateless revision, `2026-07-28`; absent in the handshake revisions. */
                "MCP-Protocol-Version"?: string;
                /** @description In the stateless revision, the body's `method`. */
                "Mcp-Method"?: string;
                /** @description In the stateless revision, for `tools/call`, the body's `params.name`. */
                "Mcp-Name"?: string;
            };
            path?: never;
            cookie?: never;
        };
        requestBody: {
            content: {
                "application/json": components["schemas"]["McpMessage"];
            };
        };
        responses: {
            /** @description The JSON-RPC response, with a `result` or an `error`. */
            200: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["McpMessage"];
                };
            };
            /** @description A notification, accepted. No body. */
            202: {
                headers: {
                    [name: string]: unknown;
                };
                content?: never;
            };
            /** @description The headers do not match the body (-32020), the revision is not served (-32022), or the body is not one JSON-RPC message. A JSON-RPC error response, not a Problem. */
            400: {
                headers: {
                    [name: string]: unknown;
                };
                content: {
                    "application/json": components["schemas"]["McpMessage"];
                };
            };
            401: components["responses"]["Unauthenticated"];
            403: components["responses"]["Forbidden"];
            413: components["responses"]["Problem"];
            415: components["responses"]["Problem"];
            503: components["responses"]["Problem"];
        };
    };
}
