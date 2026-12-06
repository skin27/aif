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
        /** Whether the Factory is up. */
        get: operations["getHealth"];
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
        /** Creates an integration with version 1 from a DIL document. It is created stopped. The document is validated first: one that does not pass is refused with 422 and its diagnostics. A runtime can still refuse a valid document when it starts (a port in use, a system it cannot reach); the integration then reads `failed` with the reason. */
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
        /** Sets the desired state to running. Answers at once with the state as it is then, usually `starting`; what follows arrives on /api/events. Play on an integration that already runs changes nothing. */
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
        /** Sets how many instances of the integration should run. While it runs, instances are added or removed now; while it is stopped, the number is used at the next Play. The number must be within the integration's `scaling` bounds (400 with `code: out-of-bounds` otherwise); a `singleton` integration cannot run more than one (409 with `code: singleton`, whose `detail` names the source that makes it one). Scaling to the number it already has changes nothing. */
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
        /** Sets the bounds within which the integration may be scaled. For a `singleton`, `maxReplicas` above 1 is refused (409, `code: singleton`). When the replicas it should run fall outside the new bounds, they are brought within them. */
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
        /** Makes a version the deployed one. It is validated again first. When the integration runs, its instances are replaced as its `scaling` class says (a singleton: the old one drains and stops, then the new one starts; a scalable one: one instance at a time), and the summary carries a `rollout`. When the new version does not become ready within the rollout deadline, the Factory deploys the version before it again (`rollout.phase: reverted`, with the reason). When it is stopped, only the deployed version changes. Deploying the version that is deployed changes nothing. Counts are kept across versions. */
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
        /** Sets the note of a target: the integration (no flow, no step), a flow (a flow, no step) or a step (both). A target has at most one note. Notes belong to the integration, not to a version: a note on a flow or step that a later version does not have stays, and is listed. */
        put: operations["putNote"];
        post?: never;
        /** Deletes the note of a target. Deleting a note that does not exist changes nothing. */
        delete: operations["deleteNote"];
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
        /** The conversations, newest first, without their messages. At most 100. */
        get: operations["listChatSessions"];
        put?: never;
        /** Starts a conversation with no messages. */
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
        /** A conversation with every message. */
        get: operations["getChatSession"];
        put?: never;
        post?: never;
        /** Deletes a conversation and its messages. Its change requests stay (they are part of the audit), with `sessionId` kept as it was. */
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
         * Sends a message of the user and answers the assistant's turn as a stream of server-sent events (read it with `fetch`, not `EventSource`, since this is a POST). The turn runs on the Factory: a client that disconnects does not stop it, and what it says is kept in the conversation either way. One turn at a time per conversation.
         * @description Events, each with a ChatEvent as data, in this order: one `turn.start`; then any number of `text.delta`, `tool.start`, `tool.end`, `ui.directive` and `change.created`, interleaved as the turn goes; then exactly one `turn.end` (also after an error, with `stopReason: error`). An event `ping` every 15 seconds while the turn runs.
         */
        post: operations["sendChatMessage"];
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
        /** Approves a pending change request and executes it. `payloadHash` must be the hash of the change as the human saw it: when the change no longer matches (the integration moved on since it was proposed, so that executing it would do something else than what was shown), the approval is refused with 409 and the request becomes `stale`. Executing a deploy, play or stop does what the REST call of that name does. The outcome is told to the assistant in its conversation. */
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
        /** Rejects a pending change request. Nothing is executed. The assistant is told. */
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
         *     Event `chat.updated`: data is a ChatSession (without messages), whenever a conversation is created, deleted (then with `deleted: true`), starts or ends a turn, or gets a message, so that a page showing it from another tab, or after its turn's stream dropped, knows to read it again.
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
             * @description A stable word for the cases a client tells apart, where one status has several meanings; absent elsewhere. `no-draft`: the 404 of a draft operation on an integration that exists but has no draft. `stale-base`: the 409 of a save whose draft is not based on the latest version. `no-change`: the 409 of a save whose draft does not differ from its base. `invalid-document`: every 422 that refuses a document (with `diagnostics`). `workbench-unavailable`: a 503 because the workbench cannot be reached. `workbench-timeout`: a 503 because the workbench did not answer in time (a large document; trying again later may work). `singleton`: a 409 because the integration may run only one instance. `out-of-bounds`: a 400 because a number of replicas is outside the scaling bounds.
             * @enum {string}
             */
            code?: "no-draft" | "stale-base" | "no-change" | "invalid-document" | "workbench-unavailable" | "workbench-timeout" | "singleton" | "out-of-bounds";
            /** @description Only on a 422 that refuses a document; at most 200. */
            diagnostics?: components["schemas"]["Diagnostic"][];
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
            /** @description Sorted by id. Every flow a runtime ever reported for the deployed version, with cumulative counts. */
            flows: components["schemas"]["FlowSummary"][];
            instances: components["schemas"]["Instance"][];
            /** Format: date-time */
            createdAt: string;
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
            /** @description Who made it. `human` in this slice; later a user or an agent session. */
            author: string;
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
            /** @enum {string} */
            author: "human" | "ai";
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
            /** @description The start of the first message of the user, at most 80 characters; empty before it. */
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
        /** @description A message of the conversation. `user` is what the user sent; `assistant` is one turn of the assistant (its text and the tools it called); `note` is what the Factory told the conversation by itself, such as the outcome of a change request. */
        ChatMessage: {
            id: string;
            /** @enum {string} */
            role: "user" | "assistant" | "note";
            /** Format: date-time */
            createdAt: string;
            /** @description For the assistant: Markdown. A client renders it without raw HTML (escaped), or as plain text. It may quote untrusted text from runtimes and documents. */
            text: string;
            context?: components["schemas"]["ChatContext"];
            toolCalls?: components["schemas"]["ToolCall"][];
            stopReason?: components["schemas"]["StopReason"];
            /** @description For an assistant message whose turn ended with `stopReason` `error`, one line on what failed. Plain text. */
            error?: string;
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
        ChangeKind: "deploy" | "play" | "stop" | "scale";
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
        /** @description What a human needs to decide, made by the Factory when the change is proposed, not by the assistant. For a deploy: the version it would replace and the one it would deploy, the diff between them (absent when nothing is deployed yet or both are equal), the validation and tests of the new version, its capabilities, and those it has that the deployed version does not. For play: the state now, the deployed version (`toVersion`), its validation, its capabilities, and those it has that the version which ran last does not (all of them when no version of the integration has run yet). For stop: the state now. For scale: the state now, the replicas from and to, and the integration's `scaling` (its class and bounds). `validation` and `tests` are absent when they could not be made (the workbench refused or did not answer); a client says so rather than showing nothing. In the list of change requests and in `change.updated`, `diff` is left out to keep them small: read the change request itself for it. */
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
        };
        ChangeRequest: {
            id: string;
            integration: components["schemas"]["IntegrationId"];
            kind: components["schemas"]["ChangeKind"];
            /** @description For `deploy`, the version to deploy. */
            version?: number;
            /** @description For `scale`, the number of instances to run. */
            replicas?: number;
            status: components["schemas"]["ChangeStatus"];
            /** @description One line, made by the Factory, such as "Deploy orders v3 (replaces v2)". */
            title: string;
            /** @description Why the assistant proposes it, in its words. Plain text, at most 2000 characters. */
            rationale?: string;
            /** @description A hash of what would be executed and of what it assumes (kind, integration, version, the deployed version and desired state at the time it was proposed). An approval must send it back. */
            payloadHash: string;
            review: components["schemas"]["ChangeReview"];
            /** @description The conversation that proposed it. */
            sessionId?: string;
            /** Format: date-time */
            createdAt: string;
            /** Format: date-time */
            decidedAt?: string;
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
    };
    parameters: {
        IntegrationId: components["schemas"]["IntegrationId"];
        SessionId: string;
        ChangeId: string;
        VersionNumber: number;
    };
    requestBodies: never;
    headers: never;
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
            404: components["responses"]["Problem"];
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
            /** @description The integration or the version does not exist. */
            404: {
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
            404: components["responses"]["Problem"];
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
        };
    };
    listChatSessions: {
        parameters: {
            query?: never;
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
        };
    };
}
