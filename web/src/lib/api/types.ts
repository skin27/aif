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
export type Ping = Schemas['Ping'];
export type Health = Schemas['Health'];
export type Problem = Schemas['Problem'];
export type FlowSummary = Schemas['FlowSummary'];

// Slice 2
export type Revision = Schemas['Revision'];
export type Scalar = Schemas['Scalar'];
export type Diagnostic = Schemas['Diagnostic'];
export type Validation = Schemas['Validation'];
export type StepKind = Schemas['StepKind'];
export type StepLink = Schemas['StepLink'];
export type StepNode = Schemas['StepNode'];
export type FlowNode = Schemas['FlowNode'];
export type FlowLink = Schemas['FlowLink'];
export type Graph = Schemas['Graph'];
export type VersionSummary = Schemas['VersionSummary'];
export type VersionDetail = Schemas['VersionDetail'];
export type VersionList = Schemas['VersionList'];
export type Target = Schemas['Target'];
export type StepChange = Schemas['StepChange'];
export type Changes = Schemas['Changes'];
export type Draft = Schemas['Draft'];
export type Edit = Schemas['Edit'];
export type SetOption = Schemas['SetOption'];
export type RemoveOption = Schemas['RemoveOption'];
export type Diff = Schemas['Diff'];
export type DiffLine = Schemas['DiffLine'];
export type Note = Schemas['Note'];
export type NoteList = Schemas['NoteList'];
export type CatalogItem = Schemas['CatalogItem'];
export type CatalogList = Schemas['CatalogList'];
export type CatalogEntry = Schemas['CatalogEntry'];
export type CatalogStep = Schemas['CatalogStep'];
export type OptionSpec = Schemas['OptionSpec'];

// Slice 3
export type AssistantStatus = Schemas['AssistantStatus'];
export type ChatSession = Schemas['ChatSession'];
export type ChatSessionList = Schemas['ChatSessionList'];
export type ChatSessionDetail = Schemas['ChatSessionDetail'];
export type ChatMessage = Schemas['ChatMessage'];
export type ChatContext = Schemas['ChatContext'];
export type ChatEvent = Schemas['ChatEvent'];
export type SendChatMessage = Schemas['SendChatMessage'];
export type StopReason = Schemas['StopReason'];
export type TileFilter = Schemas['TileFilter'];
export type ToolCall = Schemas['ToolCall'];
export type ToolTier = Schemas['ToolTier'];
export type UiDirective = Schemas['UiDirective'];
export type Usage = Schemas['Usage'];
export type ChangeKind = Schemas['ChangeKind'];
export type ChangeStatus = Schemas['ChangeStatus'];
export type ChangeRequest = Schemas['ChangeRequest'];
export type ChangeRequestList = Schemas['ChangeRequestList'];
export type ChangeReview = Schemas['ChangeReview'];
export type Capability = Schemas['Capability'];
export type TestReport = Schemas['TestReport'];
export type TestResult = Schemas['TestResult'];

// Slice 4
export type Instance = Schemas['Instance'];
export type InstanceState = Schemas['InstanceState'];
export type Scaling = Schemas['Scaling'];
export type Rollout = Schemas['Rollout'];
export type ScaleRequest = Schemas['ScaleRequest'];
export type ScalingRequest = Schemas['ScalingRequest'];

// Slice 6
export type Role = Schemas['Role'];
export type Roles = Schemas['Roles'];
export type UserRef = Schemas['UserRef'];
export type User = Schemas['User'];
export type SessionInfo = Schemas['SessionInfo'];
export type Token = Schemas['Token'];
export type TokenList = Schemas['TokenList'];
export type CreateToken = Schemas['CreateToken'];
export type CreatedToken = Schemas['CreatedToken'];
export type ChangeRequester = Schemas['ChangeRequester'];
export type AutoscaleSettings = Schemas['AutoscaleSettings'];
export type Autoscale = Schemas['Autoscale'];
export type AutoscaleDisabled = Schemas['AutoscaleDisabled'];
export type AutoscaleStep = Schemas['AutoscaleStep'];
export type SentinelSettings = Schemas['SentinelSettings'];
export type SentinelStatus = Schemas['SentinelStatus'];
export type SentinelOutcome = Schemas['SentinelOutcome'];
