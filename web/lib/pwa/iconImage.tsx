import "server-only";
import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { ImageResponse } from "next/og";
import { ICON_INK, MARK_LOW } from "./icons";

let svg: Promise<string> | undefined;

/** The site's icon as a data address, read once per build from the file the tab's icon is. */
const iconData = () => (svg ??= readFile(join(process.cwd(), "app", "icon.svg")).then((b) => `data:image/svg+xml;base64,${b.toString("base64")}`));

/**
 * The icon as a square PNG `size` wide: as the tab shows it, or, given `scale`, filling the square in the icon's own
 * colour with the mark at that share of it, for a launcher that cuts icons to its own shape.
 */
export async function iconPng(size: number, scale?: number) {
  const src = await iconData();
  const inner = Math.round(size * (scale ?? 1));
  // On a square of its own the mark sits at its middle, not at the middle of the rounded square it was drawn in.
  const lower = scale ? Math.round(inner * MARK_LOW) : 0;
  return new ImageResponse(
    (
      <div style={{ width: size, height: size, display: "flex", alignItems: "center", justifyContent: "center", background: scale ? ICON_INK : "transparent" }}>
        {/* eslint-disable-next-line @next/next/no-img-element */}
        <img src={src} width={inner} height={inner} alt="" style={{ transform: `translateY(${lower}px)` }} />
      </div>
    ),
    { width: size, height: size, headers: { "Cache-Control": "public, max-age=3600" } },
  );
}
