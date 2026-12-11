import type { Metadata } from "next";
import { loadWeek, weekMeta, WeekView } from "@/components/digest/WeekView";
import { spelled } from "@/lib/segment";
import type { SwarmParams } from "@/lib/swarm";

/** This week's report keeps up within a minute, as today's does; a past week's reads are kept once it is settled. */
export const revalidate = 60;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { week: string }> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  return weekMeta(await loadWeek(params, (await params).week));
}

/** A swarm's week, told from its log. */
export default async function WeekPage({ params }: Props) {
  return <WeekView x={await loadWeek(params, (await params).week)} />;
}
