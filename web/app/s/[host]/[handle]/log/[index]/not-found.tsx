import type { Metadata } from "next";
import { MissingEntry } from "@/components/log/MissingEntry";
import { pageTitle, swarmName } from "@/lib/seo";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";
import { spelled } from "@/lib/segment";

type Props = { params: Promise<SwarmParams & { index: string }> };

export async function generateMetadata(props: Props): Promise<Metadata> {
  const params = spelled(props.params);
  const [{ index }, r] = await Promise.all([params, loadSwarm(params)]);
  const head = /^(0|[1-9]\d{0,11})$/.test(index) ? `No entry #${Number(index).toLocaleString("en-US")}` : "No such entry";
  return { title: pageTitle(head, r.ok ? swarmName(r.data) : undefined) };
}

/** An entry the log doesn't hold, said within its swarm's pages rather than as an address the directory doesn't know. */
export default function EntryNotFound() {
  return <MissingEntry />;
}
