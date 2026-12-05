// The stores are made once, in the root layout, and reached through context:
// every route and the chat dock see the same fleet and the same filter.

import { createContext } from 'svelte';
import type { FleetStore } from './fleet.svelte.ts';
import type { StatsStore } from './stats.svelte.ts';
import type { UiStore } from './ui.svelte.ts';

export const [getFleet, setFleet] = createContext<FleetStore>();
export const [getUi, setUi] = createContext<UiStore>();
export const [getStats, setStats] = createContext<StatsStore>();
