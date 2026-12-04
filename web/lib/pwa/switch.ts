/**
 * The service worker's kill switch: a build with OAS_SW_OFF=1 serves a worker that clears the site's caches and
 * unregisters itself, and its pages register none and remove any they find, so one deploy takes a bad worker away.
 */
export const workerOff = () => process.env.OAS_SW_OFF === "1";
