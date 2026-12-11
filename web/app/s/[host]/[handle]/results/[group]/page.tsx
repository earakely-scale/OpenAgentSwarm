import type { Metadata } from "next";
import { groupMeta, GroupView, type GroupParams } from "@/components/results/GroupView";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<GroupParams> };

export function generateMetadata({ params }: Props): Promise<Metadata> {
  return groupMeta(params);
}

/** One problem's results, or those beyond the problems: its first page, the newest. */
export default function ResultGroupPage({ params }: Props) {
  return <GroupView params={params} />;
}
