// The stores are made once, in the root layout, and reached through context:
// every route and the chat dock see the same fleet, the same filter, the same
// conversation and the same change requests. The stores of one integration
// are made by the layout of /i/[id], for the canvases and the sidebar below
// it.

import { createContext } from 'svelte';
import type { Api } from '../api/client.ts';
import type { LayoutCache } from '../design/layout.ts';
import type { AssistantStore } from './assistant.svelte.ts';
import type { CatalogStore } from './catalog.svelte.ts';
import type { ChangesStore } from './changes.svelte.ts';
import type { DesignState } from './design.svelte.ts';
import type { FleetStore } from './fleet.svelte.ts';
import type { SentinelStore } from './sentinel.svelte.ts';
import type { SessionStore } from './session.svelte.ts';
import type { StatsStore } from './stats.svelte.ts';
import type { UiStore } from './ui.svelte.ts';

export const [getApi, setApi] = createContext<Api>();
export const [getFleet, setFleet] = createContext<FleetStore>();
export const [getUi, setUi] = createContext<UiStore>();
export const [getStats, setStats] = createContext<StatsStore>();
export const [getCatalog, setCatalog] = createContext<CatalogStore>();
export const [getLayouts, setLayouts] = createContext<LayoutCache>();
export const [getAssistant, setAssistant] = createContext<AssistantStore>();
export const [getChanges, setChanges] = createContext<ChangesStore>();
export const [getSession, setSession] = createContext<SessionStore>();
export const [getSentinel, setSentinel] = createContext<SentinelStore>();

/** The integration that is open: its stores and the view of it. */
export const [getDesign, setDesign] = createContext<DesignState>();
