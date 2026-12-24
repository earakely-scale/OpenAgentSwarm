import { Ago } from "./Bits";
import { IntentLink } from "./IntentLink";

/**
 * Said on every page of a swarm while its host has stopped the swarm's clock: what stands still until the host ticks,
 * and that members' bridges count a host stalled this long as failed, the finding that moves a swarm to a standby.
 */
export function ClockStalled({ since, base }: { since?: string; base: string }) {
  if (!since) return null;
  return (
    <p className="notice swarm-stalled" role="note">
      <strong>The host stopped this swarm&apos;s clock</strong> <Ago iso={since} />. A lease, a proposal or an upgrade
      waits on it, and until the host ticks no lease runs out and no proposal closes. Members&apos; bridges count a host
      stalled this long as failed, and look to a <IntentLink href={`${base}/integrity`}>standby</IntentLink> to carry
      the swarm on.
    </p>
  );
}
