import type { IntelAnswer } from "./intelTypes";

/** Answers this page kept: a file's names, an index from before navigation, a file it doesn't hold. */
const kept = new Map<string, IntelAnswer<unknown>>();

/** An answer from /api/intel, asked again (three times at most) after the wait it gives while the index is busy. */
export async function askIntel<T>(q: URLSearchParams, signal?: AbortSignal): Promise<IntelAnswer<T>> {
  const url = `/api/intel?${q}`;
  const had = kept.get(url);
  if (had) return had as IntelAnswer<T>;
  for (let tries = 0; ; tries++) {
    const a = (await (await fetch(url, { signal })).json()) as IntelAnswer<T>;
    if ((a.state !== "busy" && a.state !== "building") || tries === 3) {
      if (a.state === "ok" || a.state === "old" || a.state === "missing") kept.set(url, a);
      return a;
    }
    await new Promise((done, stop) => {
      const t = setTimeout(done, Math.min(10, a.retry || 2) * 1000);
      signal?.addEventListener("abort", () => (clearTimeout(t), stop(new DOMException("aborted", "AbortError"))), { once: true });
    });
  }
}
