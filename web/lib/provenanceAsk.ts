import type { ProvAnswer } from "./provenanceTypes";

/** Answers this page kept: a file's lines at a commit, an index from before provenance, a file it doesn't hold. */
const kept = new Map<string, ProvAnswer<unknown>>();

/** An answer from /api/provenance, asked again (three times at most) after the wait it gives while the index is busy. */
export async function askProv<T>(q: URLSearchParams, signal?: AbortSignal, fresh = false): Promise<ProvAnswer<T>> {
  const url = `/api/provenance?${q}`;
  const had = kept.get(url);
  if (had && !fresh) return had as ProvAnswer<T>;
  for (let tries = 0; ; tries++) {
    const a = (await (await fetch(url, { signal })).json()) as ProvAnswer<T>;
    if (a.state !== "busy" || tries === 3) {
      if (a.state === "ok" || a.state === "old" || a.state === "missing") kept.set(url, a);
      return a;
    }
    await new Promise((done, stop) => {
      const t = setTimeout(done, Math.min(10, a.retry || 2) * 1000);
      signal?.addEventListener("abort", () => (clearTimeout(t), stop(new DOMException("aborted", "AbortError"))), { once: true });
    });
  }
}
