import { runJob, type Job } from "./job";

/** The verifier off the page's thread: one job per message, its events posted back as they come. */
self.onmessage = (ev: MessageEvent<Job>) => {
  runJob(ev.data, (e) => self.postMessage(e)).catch((e) => self.postMessage({ t: "crash", error: String(e) }));
};
