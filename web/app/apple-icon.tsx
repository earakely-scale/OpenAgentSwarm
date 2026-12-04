import { iconPng } from "@/lib/pwa/iconImage";

/** iOS draws a home screen icon in its own rounded square, filling what's transparent with black: this one fills its own. */
export const size = { width: 180, height: 180 };
export const contentType = "image/png";

export default function AppleIcon() {
  return iconPng(180, 0.9);
}
