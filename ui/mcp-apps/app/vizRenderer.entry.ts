// Entry of the Renderer resource, dist/viz-renderer.js (#1589). It bundles the Renderer with its own @grafana/ui,
// @grafana/data and react-inlinesvg, and takes the shared packages from the App's global (sharedModules.ts). The
// icon cache fill lives here, because it must reach the react-inlinesvg that this bundle's @grafana/ui reads.
import { cacheStore } from 'react-inlinesvg';
declare const __grafanaMcpRendererIcons: Record<string, string>;
import { fillIconCache } from './iconCache';

fillIconCache(cacheStore, __grafanaMcpRendererIcons);

export * from '../renderer/renderer.js';
