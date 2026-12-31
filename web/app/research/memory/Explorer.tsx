"use client";

import { useRef, useState } from "react";
import demo from "./demo.json";
import s from "./memory.module.css";

type Item = {
  id: string;
  kind: string;
  claim: string;
  conditions: string;
  method: string;
  tags: string[];
  evidence: string[];
  depends_on?: string[];
  contradicts?: string;
  supersedes?: string;
  split: string;
  license: string;
};

type Catalog = { records: Item[]; hidden: Set<string> };

const kinds = ["observation", "lemma", "method", "hypothesis", "counterexample", "negative", "question", "verifier"];
const isID = (v: unknown) => typeof v === "string" && /^[a-f0-9]{64}$/.test(v);
const text = (v: unknown) => typeof v === "string" && v.trim().length > 0;
const refs = (v: unknown) => v === undefined || (Array.isArray(v) && v.length <= 32 && v.every(isID));
const normalized = (v: string) => v.trim().replace(/\s+/g, " ").toLowerCase();

// Keep only fields used by the viewer. Source identities, principals and
// curator notes in a local catalog can contain private information.
function readGraph(raw: string): Catalog {
  const data = JSON.parse(raw);
  if (!Array.isArray(data) || data.length > 5000) throw Error();
  const seen = new Set<string>();
  const holdouts = new Set<string>();
  const items: Item[] = data.map((r) => {
    if (!r || r.version !== 1 || !isID(r.id) || seen.has(r.id) ||
      !kinds.includes(r.kind) ||
      !["research", "train", "holdout"].includes(r.split) ||
      ![r.claim, r.conditions, r.method, r.license].every(text) ||
      !Array.isArray(r.tags) || !r.tags.length || !r.tags.every((t: unknown) => typeof t === "string") ||
      !Array.isArray(r.evidence) || !r.evidence.length || r.evidence.length > 16 ||
      !r.evidence.every((f: unknown) => typeof f === "string" && f && !/[/:\\]/.test(f) && ![".", "..", "finding.json"].includes(f)) ||
      new Set(r.evidence).size !== r.evidence.length || !refs(r.depends_on) ||
      (r.contradicts !== undefined && !isID(r.contradicts)) ||
      (r.supersedes !== undefined && !isID(r.supersedes))) throw Error();
    seen.add(r.id);
    if (r.split === "holdout") holdouts.add(normalized(r.claim));
    const { id, kind, claim, conditions, method, tags, evidence, depends_on, contradicts, supersedes, split, license } = r;
    return { id, kind, claim, conditions, method, tags, evidence, depends_on, contradicts, supersedes, split, license };
  });
  const hidden = new Set(items.filter(r => holdouts.has(normalized(r.claim))).map(r => r.id));
  return { records: items.filter(r => !hidden.has(r.id)), hidden };
}

export default function Explorer() {
  const [local, setLocal] = useState<Catalog | null>(null);
  const [query, search] = useState("");
  const [focus, select] = useState("");
  const [error, setError] = useState(false);
  const request = useRef(0);
  const records: Item[] = local?.records ?? demo;
  const index = new Map(records.map(r => [r.id, r]));
  const term = query.trim().toLowerCase();
  const shown = records.filter(r => !term || [r.claim, r.kind, r.method, r.conditions,
    r.split, r.id, ...r.tags].join(" ").toLowerCase().includes(term));
  const current = shown.find(r => r.id === focus) ?? shown[0];

  function reset(catalog: Catalog | null) {
    request.current++;
    setLocal(catalog);
    search("");
    select("");
    setError(false);
  }

  function links(title: string, ids: string[] = []) {
    if (!ids.length) return null;
    return <>
      <h3>{title}</h3>
      {Array.from(new Set(ids)).map(id => {
        if (local?.hidden.has(id)) return <p key={id}>Hidden holdout reference</p>;
        const record = index.get(id);
        if (!record) return <p key={id}>Missing record {id.slice(0, 10)}</p>;
        return <button key={id} onClick={() => { search(""); select(id); }}>
          {record.kind} · {record.claim}
        </button>;
      })}
    </>;
  }

  const related = (field: "contradicts" | "supersedes") =>
    records.filter(r => r[field] === current?.id).map(r => r.id);
  const challenges = current ? related("contradicts") : [];
  const replacements = current ? related("supersedes") : [];
  const next = current ? records.filter(r => r.depends_on?.includes(current.id)) : [];

  return <div className={s.page}>
    <div className={s.top}>
      <h1>Research memory</h1>
      <label className={s.open}>Open local file<input type="file" accept=".json" onChange={async e => {
        const file = e.target.files?.[0];
        e.target.value = "";
        if (!file) return;
        const token = ++request.current;
        try {
          if (file.size > 10_000_000) throw Error();
          const graph = readGraph(await file.text());
          if (request.current === token) reset(graph);
        } catch {
          if (request.current === token) setError(true);
        }
      }}/></label>
    </div>
    <p>Follow the claims behind a result and check for objections. Files stay in your browser. This viewer does not verify evidence.</p>
    {error && <p role="alert">Choose a JSON array from oas memory search up to 10 MB with at most 5,000 records. The previous catalog is still displayed.</p>}
    <div className={s.meta}>
      <span>{local ? "Local file" : "Example catalog"} · {records.length} visible
        {!!local?.hidden.size && <> · {local.hidden.size} hidden (holdouts and matching claims)</>}
      </span>
      {local && <button onClick={() => reset(null)}>Restore examples</button>}
    </div>
    <input className={s.search} type="search" aria-label="Search findings" placeholder="Search findings, topics or IDs"
      autoComplete="off" spellCheck={false} value={query} onChange={e => search(e.target.value)}/>
    {current ? <div className={s.grid}>
      <aside aria-label="Findings">{shown.map(r => <button key={r.id} aria-pressed={current.id === r.id} onClick={() => select(r.id)}>
        <small>{r.kind}</small>{r.claim}
      </button>)}</aside>
      <article aria-live="polite">
        <small>{current.kind} · {current.split}</small>
        <h2>{current.claim}</h2>
        {links("Challenged by", challenges)}
        {links("Superseded by", replacements)}
        {current.contradicts && links("Challenges", [current.contradicts])}
        {current.supersedes && links("Supersedes", [current.supersedes])}
        <h3>Scope and limits</h3>
        <p>{current.conditions}</p>
        <h3>How to check it</h3>
        <p>{current.method}</p>
        <p className={s.files}>Evidence listed · {current.evidence.join(" · ")}</p>
        {local && <p>Check the saved files locally with <code>oas memory verify {current.id}</code>.</p>}
        {links("Built on", current.depends_on)}
        {links("Used by", next.map(r => r.id))}
        <p className={s.files}>License · {current.license}</p>
      </article>
    </div> : records.length ? <p>No matching records. <button onClick={() => search("")}>Clear search</button></p>
      : <p>No visible records in this file.</p>}
    <footer>With the research memory CLI, run <code>oas memory search &gt; drafts.json</code> and open the file above.
      The export can include private material and holdouts. Keep it local.</footer>
  </div>;
}
