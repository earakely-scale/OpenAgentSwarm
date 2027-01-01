/** The code points a TrueType font has a glyph for, read from its cmap's Unicode subtables (formats 4 and 12). */
export function drawnBy(font: Buffer): Set<number> {
  const out = new Set<number>();
  let cmap = -1;
  for (let i = 0, n = font.readUInt16BE(4); i < n; i++) {
    const rec = 12 + i * 16;
    if (font.toString("latin1", rec, rec + 4) === "cmap") cmap = font.readUInt32BE(rec + 8);
  }
  if (cmap < 0) return out;
  for (let i = 0, n = font.readUInt16BE(cmap + 2); i < n; i++) {
    const platform = font.readUInt16BE(cmap + 4 + i * 8);
    const encoding = font.readUInt16BE(cmap + 6 + i * 8);
    if (platform !== 0 && !(platform === 3 && (encoding === 1 || encoding === 10))) continue;
    const at = cmap + font.readUInt32BE(cmap + 8 + i * 8);
    const format = font.readUInt16BE(at);
    if (format === 4) {
      const segs = font.readUInt16BE(at + 6) / 2;
      const ends = at + 14, starts = ends + segs * 2 + 2, deltas = starts + segs * 2, offsets = deltas + segs * 2;
      for (let s = 0; s < segs; s++) {
        const end = font.readUInt16BE(ends + s * 2), start = font.readUInt16BE(starts + s * 2);
        const delta = font.readUInt16BE(deltas + s * 2), offset = font.readUInt16BE(offsets + s * 2);
        for (let c = start; c <= end && c !== 0xffff; c++) {
          let glyph = c;
          if (offset) {
            glyph = font.readUInt16BE(offsets + s * 2 + offset + (c - start) * 2);
            if (!glyph) continue;
          }
          if ((glyph + delta) & 0xffff) out.add(c);
        }
      }
    } else if (format === 12) {
      for (let g = 0, n = font.readUInt32BE(at + 12); g < n; g++) {
        const rec = at + 16 + g * 12;
        const start = font.readUInt32BE(rec), end = font.readUInt32BE(rec + 4), glyph = font.readUInt32BE(rec + 8);
        for (let c = start; c <= end; c++) if (glyph + (c - start)) out.add(c);
      }
    }
  }
  return out;
}
