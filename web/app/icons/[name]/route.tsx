import { notFound } from "next/navigation";
import { APP_ICONS, MASK_SCALE } from "@/lib/pwa/icons";
import { iconPng } from "@/lib/pwa/iconImage";

export const dynamic = "force-static";
export const dynamicParams = false;

export function generateStaticParams() {
  return APP_ICONS.map((i) => ({ name: i.file }));
}

export async function GET(_req: Request, { params }: { params: Promise<{ name: string }> }) {
  const { name } = await params;
  const icon = APP_ICONS.find((i) => i.file === name);
  if (!icon) notFound();
  return iconPng(icon.size, icon.purpose === "maskable" ? MASK_SCALE : undefined);
}
