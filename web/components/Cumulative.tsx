/** A running total over time, as a step line: here, tasks accepted. Drawn on the server as SVG. */
export function Cumulative({ times, label }: { times: string[]; label: string }) {
  const ts = times.map((t) => Date.parse(t)).filter((n) => !Number.isNaN(n)).sort((a, b) => a - b);
  if (ts.length < 2) return null;
  const W = 400;
  const H = 120;
  const lo = ts[0];
  const hi = Math.max(Date.now(), ts[ts.length - 1]);
  // Half a unit of a 400-wide chart is finer than any screen draws it: the steps that land on one x rise there at once.
  const x = (ms: number) => Math.round((8 + ((ms - lo) / Math.max(1, hi - lo)) * (W - 16)) * 2) / 2;
  const y = (n: number) => Math.round((H - 18 - (n / ts.length) * (H - 42)) * 10) / 10;
  let path = `M ${x(lo)} ${y(0)}`;
  ts.forEach((t, i) => {
    const at = x(t);
    if (i === 0 || x(ts[i - 1]) !== at) path += ` L ${at} ${y(i)}`;
    if (i === ts.length - 1 || x(ts[i + 1]) !== at) path += ` L ${at} ${y(i + 1)}`;
  });
  path += ` L ${x(hi)} ${y(ts.length)}`;
  const day = (ms: number) => new Date(ms).toISOString().slice(5, 16).replace("T", " ");
  return (
    <figure className="chart" style={{ margin: 0 }}>
      <svg viewBox={`0 0 ${W} ${H}`} role="img" aria-label={`${ts.length} ${label} over time`}>
        <path d={`${path} L ${x(hi)} ${H - 18} L ${x(lo)} ${H - 18} Z`} fill="color-mix(in srgb, var(--amber) 14%, transparent)" />
        <path d={path} fill="none" stroke="var(--amber)" strokeWidth={2} />
        <text x={8} y={H - 4} className="axis" style={{ fontSize: 11 }}>
          {day(lo)} UTC
        </text>
        <text x={W - 8} y={H - 4} textAnchor="end" className="axis" style={{ fontSize: 11 }}>
          now
        </text>
        <text x={x(hi) - 4} y={y(ts.length) - 6} textAnchor="end" className="axis" style={{ fontSize: 13, fill: "var(--amber)" }}>
          {ts.length}
        </text>
      </svg>
    </figure>
  );
}
