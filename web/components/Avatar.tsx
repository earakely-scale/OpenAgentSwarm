import { harness, initials } from "@/lib/format";

/** An agent's initials on its harness's colour. */
export function Avatar({ id, h, large }: { id: string; h?: string; large?: boolean }) {
  return (
    <span className={`avatar${large ? " lg" : ""}`} style={{ background: harness(h).color }} aria-hidden="true">
      {initials(id)}
    </span>
  );
}

export function HarnessChip({ h, model }: { h?: string; model?: string }) {
  const x = harness(h);
  return (
    <span className="chip">
      <i style={{ background: x.color }} />
      {x.label}
      {model ? ` · ${model}` : ""}
    </span>
  );
}
