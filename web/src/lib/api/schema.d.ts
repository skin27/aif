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
        /** Creates an integration with version 1 from a DIL document. It is created stopped. The document is stored as it is and is not validated here: a runtime refuses a document it cannot run when it starts, and the integration then reads `failed` with the reason. */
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
    "/api/integrations/{id}/stats": {
        parameters: {
            query?: {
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
    "/api/events": {
        parameters: {
            query?: never;
            header?: never;
            path?: never;
            cookie?: never;
        };
        /**
         * The live state of the fleet, as server-sent events.
         * @description A `text/event-stream`. The first event of every connection is `fleet.snapshot`, with every integration. After that `fleet.delta` events carry only what changed, at most one a second. A comment line (`: ping`) is sent every 15 seconds when nothing else is. Nothing is replayed after a reconnect: the snapshot of the new connection is the whole truth, so a client replaces what it has. `Last-Event-ID` is ignored.
         *
         *     Event `fleet.snapshot`: data is a FleetSnapshot.
         *     Event `fleet.delta`: data is a FleetDelta.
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
        };
        /** @enum {string} */
        DesiredState: "running" | "stopped";
        /**
         * @description What is observed, against what is desired.
         *     `stopped`: desired stopped and no runtime runs.
         *     `starting`: desired running; a runtime was started and is not ready yet.
         *     `running`: desired running and every runtime instance is ready.
         *     `degraded`: desired running and it ran, but now an instance does not answer, is not ready, or a flow's source failed. `reason` says which.
         *     `failed`: desired running and the runtime exited or could not be started. `reason` says why. The Factory starts it again with a backoff; the state stays `failed` until an instance is ready.
         *     `stopping`: desired stopped and the runtime still drains.
         * @enum {string}
         */
        IntegrationState: "stopped" | "starting" | "running" | "degraded" | "failed" | "stopping";
        Counters: {
            /**
             * Format: int64
             * @description Messages processed to the end, also those an error route handled. Cumulative; never goes down.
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
            /** @description 0 when the desired state is stopped. */
            desired: number;
            ready: number;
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
            replicas: components["schemas"]["Replicas"];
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
        /** @description One runtime process (later: one pod) of the integration. */
        Instance: {
            id: string;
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
            /** @description One DIL document: DIL text, JSON, YAML or XML. At most 4 MiB. */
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
    };
    parameters: {
        IntegrationId: components["schemas"]["IntegrationId"];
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
    getIntegrationStats: {
        parameters: {
            query?: {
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
