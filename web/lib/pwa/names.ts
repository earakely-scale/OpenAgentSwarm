/** Every cache the service worker makes starts with this; the kill switch clears them all. */
export const CACHE_PREFIX = "oas-";

/** The page a navigation the network can't answer gets in its place. */
export const OFFLINE_PATH = "/offline";

/** The page the app's first shortcut opens: it goes on to Watch the swarm this device watched last. */
export const WATCH_LAST_PATH = "/watch-last";
