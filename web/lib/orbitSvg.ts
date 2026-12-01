import { CX, CY, H, layout, MAX_MEMBERS, nowSnap, W, type OrbitMember, type OrbitState, type OrbitTask } from "./orbit";

const COLOR: Record<OrbitState, string> = {
  none: "transparent",
  open: "#7a8698",
  claimed: "#3ec7b6",
  submitted: "#b48cff",
  accepted: "#f5b83d",
  human: "#ff6b6b",
};

const HARNESS: Record<string, string> = { "claude-code": "#f08a5d", codex: "#3ec7b6", hermes: "#b48cff", none: "#8d99ab" };

/** The swarm's orbit as a still SVG with literal colours and no text, for a link preview drawn on the server. */
export function orbitSvg(members: OrbitMember[], tasks: OrbitTask[]): string {
  const snap = nowSnap(tasks, members);
  const v = layout(members, snap, 0, 1.25);
  const out: string[] = [
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${W} ${H}" width="${W}" height="${H}">`,
    `<defs><radialGradient id="h" cx="50%" cy="50%" r="50%"><stop offset="0%" stop-color="#f5b83d" stop-opacity="0.4"/><stop offset="65%" stop-color="#f5b83d" stop-opacity="0.08"/><stop offset="100%" stop-color="#f5b83d" stop-opacity="0"/></radialGradient></defs>`,
    `<ellipse cx="${CX}" cy="${CY}" rx="455" ry="246" fill="none" stroke="#2e3a4b" stroke-width="2" stroke-dasharray="2 10"/>`,
    `<ellipse cx="${CX}" cy="${CY}" rx="300" ry="160" fill="none" stroke="#2e3a4b" stroke-width="1.6" stroke-dasharray="1 7"/>`,
  ];
  for (const m of members.slice(0, MAX_MEMBERS)) {
    const g = v.agent.get(m.id);
    if (g) out.push(`<line x1="${g.x.toFixed(1)}" y1="${g.y.toFixed(1)}" x2="${CX}" y2="${CY}" stroke="#2e3a4b" stroke-width="1.6" stroke-dasharray="3 8"/>`);
  }
  out.push(`<circle cx="${CX}" cy="${CY}" r="${(v.coreR * 2).toFixed(1)}" fill="url(#h)"/>`);
  out.push(`<circle cx="${CX}" cy="${CY}" r="${v.coreR.toFixed(1)}" fill="#1a1508" stroke="#f5b83d" stroke-opacity="0.6" stroke-width="2"/>`);
  for (const [id, t] of snap.tasks) {
    const p = v.pos.get(id);
    if (!p || t.s === "none") continue;
    const r = t.s === "accepted" ? 5.4 : t.s === "open" ? 5 : 8;
    out.push(`<circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="${r}" fill="${COLOR[t.s]}"${t.s === "open" ? ' fill-opacity="0.75"' : ""}/>`);
  }
  for (const m of members.slice(0, MAX_MEMBERS)) {
    const g = v.agent.get(m.id);
    if (!g) continue;
    const c = HARNESS[m.harness ?? ""] ?? "#6aa8ff";
    out.push(`<circle cx="${g.x.toFixed(1)}" cy="${g.y.toFixed(1)}" r="${(g.r + 8).toFixed(1)}" fill="none" stroke="${c}" stroke-opacity="0.5" stroke-width="2"/>`);
    out.push(`<circle cx="${g.x.toFixed(1)}" cy="${g.y.toFixed(1)}" r="${g.r.toFixed(1)}" fill="${c}"/>`);
  }
  out.push("</svg>");
  return out.join("");
}
