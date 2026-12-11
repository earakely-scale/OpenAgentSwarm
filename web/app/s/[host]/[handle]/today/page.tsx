import type { Metadata } from "next";
import { dayMeta, DayView, loadDay } from "@/components/digest/DayView";
import { spelled } from "@/lib/segment";
import type { SwarmParams } from "@/lib/swarm";

/** Today moves on at midnight UTC within a minute, as today's dated page keeps up within one. */
export const revalidate = 60;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams> };

/** Today's page is its dated day's, which it names as its address: one story, at the address it keeps. */
export async function generateMetadata(props: Props): Promise<Metadata> {
  return dayMeta(await loadDay(spelled(props.params), undefined), true);
}

/** The swarm's day so far, at an address that is always today's. */
export default async function TodayPage({ params }: Props) {
  return <DayView x={await loadDay(params, undefined)} />;
}
