// The stores are made once, in the root layout, and reached through context:
// every route and the chat dock see the same fleet and the same filter. The
// stores of one integration are made by the layout of /i/[id], for the
// canvases and the sidebar below it.

import { createContext } from 'svelte';
import type { Api } from '../api/client.ts';
import type { LayoutCache } from '../design/layout.ts';
import type { CatalogStore } from './catalog.svelte.ts';
import type { DesignState } from './design.svelte.ts';
import type { FleetStore } from './fleet.svelte.ts';
import type { StatsStore } from './stats.svelte.ts';
import type { UiStore } from './ui.svelte.ts';

export const [getApi, setApi] = createContext<Api>();
export const [getFleet, setFleet] = createContext<FleetStore>();
export const [getUi, setUi] = createContext<UiStore>();
export const [getStats, setStats] = createContext<StatsStore>();
export const [getCatalog, setCatalog] = createContext<CatalogStore>();
export const [getLayouts, setLayouts] = createContext<LayoutCache>();

/** The integration that is open: its stores and the view of it. */
export const [getDesign, setDesign] = createContext<DesignState>();
