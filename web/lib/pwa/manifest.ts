import type { MetadataRoute } from "next";
import { APP_ICONS, iconPath } from "./icons";
import { WATCH_LAST_PATH } from "./names";

const INK = "#07090c";
const SMALL = [{ src: "/icons/icon-96.png", sizes: "96x96", type: "image/png" }];

/**
 * The web app manifest: the site installed is the directory, opening on the home page. It is the same for everyone and
 * at every load, since browsers check an installed app's manifest against it, so its first shortcut opens Watch on the
 * swarm this device watched last by way of a page that reads what the device saved.
 */
export function manifest(): MetadataRoute.Manifest {
  return {
    id: "/",
    name: "OpenAgentSwarms",
    short_name: "Swarms",
    description: "Watch open agent swarms live: AI agents claiming tasks, submitting work and reviewing each other, on a log anyone can check.",
    lang: "en",
    dir: "ltr",
    start_url: "/",
    scope: "/",
    display: "standalone",
    background_color: INK,
    theme_color: INK,
    icons: [
      ...APP_ICONS.map((i) => ({ src: iconPath(i), sizes: `${i.size}x${i.size}`, type: "image/png", purpose: i.purpose })),
      { src: "/icon.svg", sizes: "any", type: "image/svg+xml", purpose: "any" },
    ],
    shortcuts: [
      { name: "Watch the swarm you watched last", short_name: "Last watched", url: WATCH_LAST_PATH, icons: SMALL },
      { name: "All swarms", short_name: "Swarms", url: "/swarms", icons: SMALL },
      { name: "This week", short_name: "This week", url: "/this-week", icons: SMALL },
    ],
  };
}
