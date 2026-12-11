/**
 * The parts of the page that couldn't be read and want the page read again every 30 seconds, as they say it is
 * (useReadAgain), and the AutoRefreshes mounted to do it: a swarm's page has one, which reads the page for them however
 * it follows its swarm; a site page has none, and the parts read it themselves. Shared here so that neither module
 * loads the other.
 */
export const readAgain = { unread: 0, scheduling: 0, at: 0 };
