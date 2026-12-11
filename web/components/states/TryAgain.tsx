import { Again } from "./Again";
import { StateStyle } from "./StateStyle";
import { FAILED_CSS } from "./styles";

/**
 * Reads the page again, for a part of it the index didn't answer, and has the page try every 30 seconds on its own.
 * Rendered on the server, it hands the button when the page was rendered, so a try can tell a new render from the
 * copy the site keeps. Its words' styles come from here, the server, so the button's script carries none.
 */
export function TryAgain({ describedBy, primary }: { describedBy?: string; primary?: boolean }) {
  return (
    <>
      <StateStyle name="failed" css={FAILED_CSS} />
      <Again describedBy={describedBy} primary={primary} at={Date.now()} />
    </>
  );
}
