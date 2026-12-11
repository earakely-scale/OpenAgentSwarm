import type { Metadata } from "next";
import { dayMeta, DayView, loadDay } from "@/components/digest/DayView";
import { spelled } from "@/lib/segment";
import type { SwarmParams } from "@/lib/swarm";

/** Today's page is never more than a minute behind; a past day's reads are kept for a day once it is settled
 * (`reportReads`), and its facts are counted from the timeline every page shares. */
export const revalidate = 60;

export async function generateStaticParams() {
  return [];
}

type Props = { params: Promise<SwarmParams & { date: string }> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  return dayMeta(await loadDay(params, (await params).date));
}

/** A swarm's day, told from its log. */
export default async function DayPage({ params }: Props) {
  return <DayView x={await loadDay(params, (await params).date)} />;
}
