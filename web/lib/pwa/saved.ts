/**
 * What this browser keeps of the swarms its visitor watched, for the offline page: each swarm as its live page last
 * held it, in IndexedDB, newest first, at most KEEP. It's only ever this browser's, and only what the pages show anyway.
 * Every call settles, empty when storage is refused (a private window, a full disk).
 */

import type { Counts, HoldRow, LiveEvent, LiveMember, LiveTask } from "@/lib/live";

export type SavedSwarm = {
  v: 1;
  id: string;
  host: string;
  handle: string;
  name: string;
  goal: string;
  /** When the page last saved it, in ms. */
  at: number;
  tasks: LiveTask[];
  /** The counts of all its tasks, when `tasks` is the part of a big swarm its page held. */
  counts?: Counts;
  /** What each agent held of all its tasks, likewise. */
  holds?: HoldRow[];
  members: LiveMember[];
  /** Its newest events, newest first. */
  events: LiveEvent[];
};

const DB = "oas-offline";
const STORE = "swarms";
const KEEP = 8;
/** A host and a handle as the index gives them, so a saved swarm's address is only ever a swarm's. */
const HOST = /^[a-z0-9.-]{1,253}(:[0-9]{1,5})?$/;
const HANDLE = /^[a-z0-9][a-z0-9-]{0,40}$/;

function open(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB, 1);
    req.onupgradeneeded = () => req.result.createObjectStore(STORE, { keyPath: "id" });
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
    req.onblocked = () => reject(new Error("blocked"));
  });
}

async function withStore<T>(mode: IDBTransactionMode, f: (s: IDBObjectStore) => IDBRequest<T> | void): Promise<T | undefined> {
  const db = await open();
  try {
    return await new Promise<T | undefined>((resolve, reject) => {
      const tx = db.transaction(STORE, mode);
      const req = f(tx.objectStore(STORE));
      tx.oncomplete = () => resolve(req ? req.result : undefined);
      tx.onerror = () => reject(tx.error);
      tx.onabort = () => reject(tx.error);
    });
  } finally {
    db.close();
  }
}

const valid = (s: unknown): s is SavedSwarm => {
  const x = s as SavedSwarm | null;
  const counts = x?.counts === undefined || (["open", "claimed", "submitted", "accepted", "needs_human"] as const).every((k) => typeof x.counts?.[k] === "number");
  const holds = x?.holds === undefined || (Array.isArray(x.holds) && x.holds.every((r) => Array.isArray(r) && typeof r[0] === "string" && typeof r[1] === "number" && typeof r[2] === "number"));
  return !!x && x.v === 1 && typeof x.id === "string" && HOST.test(x.host) && HANDLE.test(x.handle) && typeof x.at === "number" && Array.isArray(x.tasks) && Array.isArray(x.members) && Array.isArray(x.events) && counts && holds;
};

export const savable = (host: string, handle: string) => HOST.test(host) && HANDLE.test(handle);

/** Every saved swarm, the most recently seen first. */
export async function listSaved(): Promise<SavedSwarm[]> {
  try {
    const all = (await withStore<unknown[]>("readonly", (s) => s.getAll())) ?? [];
    return all.filter(valid).sort((a, b) => b.at - a.at);
  } catch {
    return [];
  }
}

export async function save(s: SavedSwarm): Promise<void> {
  if (!savable(s.host, s.handle)) return;
  try {
    await withStore("readwrite", (store) => void store.put(s));
    const all = await listSaved();
    if (all.length > KEEP) await withStore("readwrite", (store) => all.slice(KEEP).forEach((x) => store.delete(x.id)));
  } catch {}
}

/** A connection for a live page to hold while it shows a swarm; none where storage is refused. */
export const connect = (): Promise<IDBDatabase | undefined> => open().catch(() => undefined);

/**
 * Saves a swarm on a connection the page already holds, starting before this returns: a page going away can't wait for
 * a connection to open, but a transaction it started commits. Trimming to KEEP is left to the next save.
 */
export function saveNow(db: IDBDatabase, s: SavedSwarm) {
  if (!savable(s.host, s.handle)) return;
  try {
    const tx = db.transaction(STORE, "readwrite");
    tx.objectStore(STORE).put(s);
    tx.commit();
  } catch {}
}

/** Forgets one swarm, or every one. */
export async function forget(id?: string): Promise<void> {
  try {
    await withStore("readwrite", (s) => void (id ? s.delete(id) : s.clear()));
  } catch {}
}
