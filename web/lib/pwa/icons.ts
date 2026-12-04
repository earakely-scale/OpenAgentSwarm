/**
 * The app icons the manifest lists, drawn from the site's own icon (app/icon.svg) at each size an install asks for.
 * An "any" icon is the icon as the tab shows it; a maskable one fills its square and keeps the mark inside the circle
 * Android may cut it to, at 40% of its width from the centre.
 */

export type AppIcon = { file: string; size: number; purpose: "any" | "maskable" };

const ANY = [48, 72, 96, 128, 144, 152, 192, 256, 384, 512];
const MASKABLE = [192, 512];

export const APP_ICONS: AppIcon[] = [
  ...ANY.map((size) => ({ file: `icon-${size}.png`, size, purpose: "any" as const })),
  ...MASKABLE.map((size) => ({ file: `maskable-${size}.png`, size, purpose: "maskable" as const })),
];

export const iconPath = (i: AppIcon) => `/icons/${i.file}`;

/** The mark's share of a full square: the icon's rounded square vanishes into one of its own colour. */
export const MASK_SCALE = 0.82;
/** How far above its square's middle icon.svg draws its mark (between y 4.4 and 23.4 of 32), as a share of its width. */
export const MARK_LOW = (16 - (4.4 + 23.4) / 2) / 32;
export const ICON_INK = "#121720";
