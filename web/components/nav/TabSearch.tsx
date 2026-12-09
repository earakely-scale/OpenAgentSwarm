"use client";

import { useRouter } from "next/navigation";
import { navigate } from "@/lib/nav";

/**
 * The tabs' search box: a plain form a browser without JavaScript sends as it is, which once the page has hydrated
 * moves to the tasks it finds as a link does (lib/nav.ts), fetching the tasks' route as the box is reached for. It
 * takes next/form's place, whose runtime every swarm page carried.
 */
export function TabSearch({ action }: { action: string }) {
  const router = useRouter();
  const reach = () => router.prefetch(action);
  return (
    <form
      action={action}
      className="tab-search"
      role="search"
      onPointerEnter={reach}
      onFocus={reach}
      onSubmit={(e) => {
        e.preventDefault();
        const q = new FormData(e.currentTarget).get("q");
        navigate(router, `${action}?${new URLSearchParams({ q: typeof q === "string" ? q : "" })}`);
      }}
    >
      <input type="search" name="q" placeholder="Search tasks" aria-label="Search this swarm's tasks" />
    </form>
  );
}
