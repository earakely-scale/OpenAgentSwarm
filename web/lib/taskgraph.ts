import type { Task } from "./types";

/** The most tasks the map draws; a bigger graph keeps its most recently active groups and the list has the rest. */
export const MAP_CAP = 150;

/**
 * Sizes in pixels: wide is the left-to-right layout, narrow the top-to-bottom one phones get. A pass is the room an
 * edge takes where it crosses a column it skips.
 */
export const BOX = { h: 46, space: 12, pass: 4, passSpace: 9, gap: 34, narrowH: 46, narrowRow: 54, narrowGap: 18 };

export type MapNode = {
  t: Task;
  /** The longest chain of tasks it builds on: roots are 0. */
  layer: number;
  /** Top of its box in the wide layout. */
  y: number;
  /** Top of its box in the narrow layout. */
  row: number;
  parents: number[];
  children: number[];
  /** How many tasks build on it, directly or through others, and how many of those are accepted. */
  steps: number;
  done: number;
};

/** What a task builds on (from) to the task (to); via is the height at which it crosses each column between them. */
export type MapEdge = { from: number; to: number; needs: boolean; via: number[] };

export type TaskGraph = {
  nodes: MapNode[];
  /** Node indices in reading order: each group's roots, each followed by what builds on it. */
  order: number[];
  /** The links drawn: each one no longer chain of links already makes. */
  edges: MapEdge[];
  layers: number;
  groups: number;
  height: number;
  narrowHeight: number;
  /** Tasks that build on another or that another builds on, drawn or not. */
  linked: number;
  /** Tasks that do neither. */
  alone: Task[];
  up: Set<number>[];
  down: Set<number>[];
};

type Slot = { h: number; up: number[]; down: number[] };

const push = (m: Map<string, string[]>, k: string, v: string) => {
  const l = m.get(k);
  if (l) l.push(v);
  else m.set(k, [v]);
};

/** Positions in a fixed order nearest to the wanted ones, each at least its offset from the first (pool adjacent violators). */
function pack(want: number[], offset: number[]): number[] {
  const blocks: { sum: number; n: number }[] = [];
  want.forEach((v, i) => {
    blocks.push({ sum: v - offset[i], n: 1 });
    while (blocks.length > 1) {
      const b = blocks[blocks.length - 1];
      const a = blocks[blocks.length - 2];
      if (a.sum / a.n <= b.sum / b.n) break;
      a.sum += b.sum;
      a.n += b.n;
      blocks.pop();
    }
  });
  const out: number[] = [];
  for (const b of blocks) for (let k = 0; k < b.n; k++) out.push(b.sum / b.n + offset[out.length]);
  return out;
}

const mean = (xs: number[], at: ArrayLike<number>, own: number) => (xs.length ? xs.reduce((s, j) => s + at[j], 0) / xs.length : own);

/**
 * The tasks that build on one another as a layered graph, laid out once: a column per layer, a band per connected
 * group with the most recently active first, rows ordered by barycenters to cut crossings.
 */
export function taskGraph(tasks: Task[], cap = MAP_CAP): TaskGraph {
  const byId = new Map(tasks.map((t) => [t.id, t]));
  const ups = new Map<string, string[]>();
  const downs = new Map<string, string[]>();
  for (const t of tasks)
    for (const r of new Set(t.refs ?? []))
      if (r !== t.id && byId.has(r)) {
        push(ups, t.id, r);
        push(downs, r, t.id);
      }
  const isLinked = (id: string) => ups.has(id) || downs.has(id);
  const linked = tasks.filter((t) => isLinked(t.id));
  const older = (a: string, b: string) => {
    const x = byId.get(a)!;
    const y = byId.get(b)!;
    return String(x.created ?? "").localeCompare(String(y.created ?? "")) || x.title.localeCompare(y.title, "en", { numeric: true });
  };

  const seen = new Set<string>();
  const comps: { ids: string[]; latest: string }[] = [];
  for (const t of linked) {
    if (seen.has(t.id)) continue;
    const ids = [t.id];
    seen.add(t.id);
    for (let k = 0; k < ids.length; k++)
      for (const o of [...(ups.get(ids[k]) ?? []), ...(downs.get(ids[k]) ?? [])])
        if (!seen.has(o)) {
          seen.add(o);
          ids.push(o);
        }
    comps.push({ ids, latest: ids.reduce((m, id) => (String(byId.get(id)!.updated ?? "") > m ? String(byId.get(id)!.updated) : m), "") });
  }
  comps.sort((a, b) => b.latest.localeCompare(a.latest));

  // Breadth first from each group's roots, so a group the cap cuts keeps what its drawn tasks build on.
  const ids: string[] = [];
  const groupOf: number[] = [];
  let groups = 0;
  for (const c of comps) {
    if (ids.length >= cap) break;
    const q: string[] = [];
    const got = new Set<string>();
    for (const start of [...c.ids.filter((id) => !ups.has(id)).sort(older), ...c.ids]) {
      if (got.has(start)) continue;
      got.add(start);
      q.push(start);
      for (let k = q.length - 1; k < q.length; k++)
        for (const d of [...(downs.get(q[k]) ?? [])].sort(older))
          if (!got.has(d)) {
            got.add(d);
            q.push(d);
          }
    }
    for (const id of q.slice(0, cap - ids.length)) {
      ids.push(id);
      groupOf.push(groups);
    }
    groups++;
  }
  // The group the cap cuts keeps only what still links to a task drawn: a root whose steps were cut would look alone.
  const drawn = new Set(ids);
  for (let i = ids.length - 1; i >= 0 && groupOf[i] === groups - 1; i--)
    if (![...(ups.get(ids[i]) ?? []), ...(downs.get(ids[i]) ?? [])].some((o) => drawn.has(o))) {
      ids.splice(i, 1);
      groupOf.splice(i, 1);
    }
  if (groups && groupOf.at(-1) !== groups - 1) groups--;
  const n = ids.length;
  const at = new Map(ids.map((id, i) => [id, i]));
  const refs = ids.map((id) => (ups.get(id) ?? []).filter((p) => at.has(p)).map((p) => at.get(p)!));

  // Longest path from a root; an edge that would close a cycle (two tasks naming each other) is left out.
  const layer = new Array<number>(n).fill(-1);
  const busy = new Uint8Array(n);
  const depth = (i: number): number => {
    if (layer[i] >= 0) return layer[i];
    busy[i] = 1;
    let d = 0;
    for (const p of refs[i]) if (!busy[p]) d = Math.max(d, depth(p) + 1);
    busy[i] = 0;
    return (layer[i] = d);
  };
  for (let i = 0; i < n; i++) depth(i);
  const parents = refs.map((ps, i) => ps.filter((p) => layer[p] < layer[i]));
  const children: number[][] = ids.map(() => []);
  parents.forEach((ps, i) => ps.forEach((p) => children[p].push(i)));
  const layers = n ? Math.max(...layer) + 1 : 0;

  const byLayer = [...Array(n).keys()].sort((a, b) => layer[a] - layer[b]);
  const up = ids.map(() => new Set<number>());
  const down = ids.map(() => new Set<number>());
  for (const i of byLayer)
    for (const p of parents[i]) {
      up[i].add(p);
      up[p].forEach((a) => up[i].add(a));
    }
  for (const i of [...byLayer].reverse())
    for (const c of children[i]) {
      down[i].add(c);
      down[c].forEach((d) => down[i].add(d));
    }
  // A link that a longer chain already makes isn't drawn: a step naming its plan and the plan's target hangs off the
  // plan alone. What builds on what, and so every chain, stays the same.
  const direct = parents.map((ps, c) => ps.filter((p) => !children[p].some((q) => q !== c && down[q].has(c))));
  const next: number[][] = ids.map(() => []);
  direct.forEach((ps, i) => ps.forEach((p) => next[p].push(i)));

  // The layout orders and places slots: the tasks, then a pass for each column an edge skips.
  const slots: Slot[] = ids.map(() => ({ h: BOX.h, up: [], down: [] }));
  const lanes: number[][][] = Array.from({ length: groups }, () => Array.from({ length: layers }, () => []));
  for (let i = 0; i < n; i++) lanes[groupOf[i]][layer[i]].push(i);
  const routes: { from: number; to: number; via: number[] }[] = [];
  direct.forEach((ps, c) =>
    ps.forEach((p) => {
      const via: number[] = [];
      let prev = p;
      for (let l = layer[p] + 1; l <= layer[c]; l++) {
        const hop = l === layer[c] ? c : slots.length;
        if (hop !== c) {
          slots.push({ h: BOX.pass, up: [], down: [] });
          lanes[groupOf[c]][l].push(hop);
          via.push(hop);
        }
        slots[prev].down.push(hop);
        slots[hop].up.push(prev);
        prev = hop;
      }
      routes.push({ from: p, to: c, via });
    }),
  );

  const pos = new Float64Array(slots.length);
  const place = (lane: number[]) => lane.forEach((i, k) => (pos[i] = k));
  const sortBy = (lane: number[], near: (i: number) => number[]) => {
    const key = new Map(lane.map((i) => [i, mean(near(i), pos, pos[i])]));
    lane.sort((a, b) => key.get(a)! - key.get(b)!);
    place(lane);
  };
  for (const g of lanes) {
    g.forEach(place);
    for (let it = 0; it < 4; it++) {
      for (let l = 1; l < layers; l++) sortBy(g[l], (i) => slots[i].up);
      for (let l = layers - 2; l >= 0; l--) sortBy(g[l], (i) => slots[i].down);
    }
  }

  // Each slot's centre sits as near the mean of its neighbours' as the slots above and below it allow; a band per group.
  const cy = new Float64Array(slots.length);
  let top = 0;
  for (const g of lanes) {
    const offsets = g.map((lane) => {
      const o = [0];
      for (let k = 1; k < lane.length; k++) {
        const a = slots[lane[k - 1]];
        const b = slots[lane[k]];
        o.push(o[k - 1] + (a.h + b.h) / 2 + (a.h === BOX.h && b.h === BOX.h ? BOX.space : BOX.passSpace));
      }
      return o;
    });
    g.forEach((lane, l) => lane.forEach((i, k) => (cy[i] = offsets[l][k])));
    const settle = (l: number, near: (i: number) => number[]) =>
      pack(g[l].map((i) => mean(near(i), cy, cy[i])), offsets[l]).forEach((v, k) => (cy[g[l][k]] = v));
    for (let l = 1; l < layers; l++) settle(l, (i) => slots[i].up);
    for (let l = layers - 2; l >= 0; l--) settle(l, (i) => slots[i].down);
    for (let l = 1; l < layers; l++) settle(l, (i) => slots[i].up);
    const all = g.flat();
    const min = Math.min(...all.map((i) => cy[i] - slots[i].h / 2));
    const max = Math.max(...all.map((i) => cy[i] + slots[i].h / 2));
    for (const i of all) cy[i] += top - min;
    top += max - min + BOX.gap;
  }

  const order: number[] = [];
  const walked = new Uint8Array(n);
  const walk = (i: number) => {
    if (walked[i]) return;
    walked[i] = 1;
    order.push(i);
    [...next[i]].sort((a, b) => cy[a] - cy[b]).forEach(walk);
  };
  for (const g of lanes) g[0].forEach(walk);
  const row = new Float64Array(n);
  order.forEach((i, k) => (row[i] = k * BOX.narrowRow + groupOf[i] * BOX.narrowGap));

  const nodes: MapNode[] = ids.map((id, i) => ({
    t: byId.get(id)!,
    layer: layer[i],
    y: cy[i] - BOX.h / 2,
    row: row[i],
    parents: parents[i],
    children: children[i],
    steps: down[i].size,
    done: [...down[i]].filter((d) => byId.get(ids[d])!.status === "accepted").length,
  }));
  return {
    nodes,
    order,
    edges: routes.map((r) => ({ from: r.from, to: r.to, needs: !!byId.get(ids[r.to])!.needs?.includes(ids[r.from]), via: r.via.map((d) => cy[d]) })),
    layers,
    groups,
    height: Math.max(0, top - BOX.gap),
    narrowHeight: n ? row[order[n - 1]] + BOX.narrowH : 0,
    linked: linked.length,
    alone: tasks.filter((t) => !isLinked(t.id)),
    up,
    down,
  };
}
