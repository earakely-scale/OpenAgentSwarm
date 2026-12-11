import { why } from "./states";

/**
 * Why a read the browser made of one of the site's own routes failed, in a reader's words, from the answer's status and
 * the route's own error word, never from the browser's message, which differs by engine. No status is a read that
 * never reached the site; a status that isn't an error is an answer that couldn't be read. Apart from lib/states.ts,
 * which every swarm page loads, so only the parts that read in the browser carry it.
 */
export function siteWhy(status?: number, error?: unknown): string {
  if (status === undefined) return "this browser couldn't reach the site";
  if (status === 429 || error === "busy") return why("busy").said;
  if (error === "the index isn't answering") return error;
  if (error === "no such swarm") return "the index doesn't list this swarm";
  if (status === 503) return why("not ready").said;
  if (status < 400) return "the site's answer couldn't be read";
  return `the site answered with an error (${status})`;
}
