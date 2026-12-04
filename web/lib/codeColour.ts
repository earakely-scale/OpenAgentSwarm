import type { CSSProperties } from "react";

/** A token's colours in the two schemes as one string, the dark theme's and then, after a space, the light one's: how
 * a diff's palette and a search snippet's tokens carry them to the browser. */
export const colourPair = (dark?: string, light?: string) => (dark ? (light ? `${dark} ${light}` : dark) : undefined);

const HEX = /^#[0-9a-f]{3,8}$/i;

/** The style that draws a token in its colour pair: the dark colour, and the light one as --shiki-light, which
 * globals.css puts in its place in light, as it does for highlighted code. */
export function tokenStyle(pair?: string): CSSProperties | undefined {
  if (!pair) return undefined;
  const [color, light] = pair.split(" ");
  if (!HEX.test(color)) return undefined;
  return light && HEX.test(light) ? ({ color, "--shiki-light": light } as CSSProperties) : { color };
}
