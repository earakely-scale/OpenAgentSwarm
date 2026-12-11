import { Again } from "./Again";

/**
 * Reads the page again, for a part of it the index didn't answer, and has the page try every 30 seconds on its own.
 * Rendered on the server, it hands the button when the page was rendered, so a try can tell a new render from the
 * copy the site keeps.
 */
export function TryAgain({ describedBy, primary }: { describedBy?: string; primary?: boolean }) {
  return <Again describedBy={describedBy} primary={primary} at={Date.now()} />;
}
