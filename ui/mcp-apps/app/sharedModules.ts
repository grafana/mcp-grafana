// The packages this App shares with code loaded at run time, so that code uses the same React and Emotion instances
// (#1589). A second React breaks hooks, and a second Emotion cache splits the styles. sharedModules.config.ts lists
// them and generates virtual:shared-modules.
import icons from '../renderer/icons.json';
import { SHARED_MODULES_GLOBAL, sharedModules } from 'virtual:shared-modules';

export { SHARED_MODULES_GLOBAL, sharedModules };

/** Puts {@link sharedModules} on the global. Call it before the first render. */
export function exposeSharedModules(target: object = globalThis): void {
  // Keep the icon assets in the App so the separate Renderer resource stays below 4 MiB.
  Object.defineProperty(target, '__grafanaMcpRendererIcons', { value: icons, configurable: true });
  Object.defineProperty(target, SHARED_MODULES_GLOBAL, { value: sharedModules, configurable: true });
}
