import { TRUSTED, trustedTypesPolicy } from "@/lib/trustedTypes";

// A page Next sends as a shell for its client to render (one not found by a swarm's route, or failed) runs no script
// of the head's, so the policy is made here, before any client module a platform adds (next.config.ts) and before
// React renders the page.
trustedTypesPolicy(TRUSTED);
