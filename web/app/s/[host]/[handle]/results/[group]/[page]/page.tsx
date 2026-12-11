import type { Metadata } from "next";
import { groupMeta, GroupView, type GroupParams } from "@/components/results/GroupView";

export const revalidate = 30;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<GroupParams & { page: string }> };

export function generateMetadata({ params }: Props): Promise<Metadata> {
  return groupMeta(params);
}

/** A later page of a long group's results, older than the one before it. */
export default function ResultGroupMorePage({ params }: Props) {
  return <GroupView params={params} />;
}
