// Short names for the shapes of the contract. Nothing is declared here that
// the contract has: every type is read from the generated schema.

import type { components } from './schema.d.ts';

type Schemas = components['schemas'];

export type IntegrationId = Schemas['IntegrationId'];
export type IntegrationSummary = Schemas['IntegrationSummary'];
export type IntegrationDetail = Schemas['IntegrationDetail'];
export type IntegrationList = Schemas['IntegrationList'];
export type IntegrationState = Schemas['IntegrationState'];
export type DesiredState = Schemas['DesiredState'];
export type Counters = Schemas['Counters'];
export type Replicas = Schemas['Replicas'];
export type StatsSeries = Schemas['StatsSeries'];
export type StatsBucket = Schemas['StatsBucket'];
export type FleetSnapshot = Schemas['FleetSnapshot'];
export type FleetDelta = Schemas['FleetDelta'];
export type Health = Schemas['Health'];
export type Problem = Schemas['Problem'];
