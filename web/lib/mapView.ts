import { importGraph, type MapFile } from "./codemap";

/** The most files a code map draws: past these a folder's tiles are smaller than a phone's pixel, and its page heavy. */
export const MAP_FILES = 1000;

/**
 * What a code map draws of a folder: every file, or past MAP_FILES the files its import graph draws and the largest of
 * the rest, with how many it has in all and their bytes, which the map says it leaves out.
 */
export function mapView(files: MapFile[]): { files: MapFile[]; whole?: { files: number; bytes: number } } {
  if (files.length <= MAP_FILES) return { files };
  const keep = new Set(importGraph(files).nodes.flatMap((n) => (n.file ? [n.file.path] : [])));
  for (const f of [...files].sort((a, b) => b.size - a.size)) {
    if (keep.size >= MAP_FILES) break;
    keep.add(f.path);
  }
  return { files: files.filter((f) => keep.has(f.path)), whole: { files: files.length, bytes: files.reduce((n, f) => n + f.size, 0) } };
}
