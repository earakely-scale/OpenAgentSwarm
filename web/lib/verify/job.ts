import { verify, type Event, type Options } from "./run";
import { proxySource } from "./source";
import { tampered, type Tamper } from "./tamper";

/** What the page asks a verifier to check: a swarm, through the site's pass-through of its host at base. */
export type Job = Omit<Options, "emit"> & { base: string; tamper?: Tamper };

/** What a job posts back: the verifier's events, what a tamper demo changed, or that the worker stopped. */
export type JobEvent = Event | { t: "tampered"; changed: Tamper } | { t: "crash"; error: string };

/** Runs one verification and hands on every event it emits, its verdict last. A tamper demo's run saves nothing. */
export async function runJob(job: Job, post: (e: JobEvent) => void) {
  const { base, tamper, ...o } = job;
  const src = proxySource(base);
  await verify(tamper ? tampered(src, tamper, (changed) => post({ t: "tampered", changed })) : src, { ...o, dry: o.dry || !!tamper, emit: post });
}
