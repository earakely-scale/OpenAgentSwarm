import { EntryAddress } from "@/components/log/MissingEntry";
import { loadSwarm, type SwarmParams } from "@/lib/swarm";

/** The address's last part as it was typed: Next hands it on percent-encoded. */
const typed = (s: string) => {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
};

/** Hands the page for an entry the log doesn't hold, which takes no props, the swarm's log as the index has it. */
export default async function EntryLayout({ children, params }: { children: React.ReactNode; params: Promise<SwarmParams & { index: string }> }) {
  const [{ index }, r] = await Promise.all([params, loadSwarm(params)]);
  if (!r.ok) return children;
  const d = r.data;
  return <EntryAddress value={{ host: d.host, handle: d.handle, index: typed(index), followed: d.followed, entries: d.entries }}>{children}</EntryAddress>;
}
