import { workerOff } from "@/lib/pwa/switch";
import { InstallableClient } from "./InstallableClient";

/** The site as an app: its service worker, registered once a page is idle, and the reload a page open across a deploy offers. */
export function Installable() {
  return <InstallableClient off={workerOff()} />;
}
