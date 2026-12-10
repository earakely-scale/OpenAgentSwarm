"use client";

import { createContext, useContext } from "react";
import type { LiveEvent, World } from "@/lib/live";
import type { LiveStatus } from "./useSwarmStream";

/** A batch of events as it arrived, with the swarm as it stood just before it, which a play-by-play words them against. */
export type Arrival = { events: LiveEvent[]; before: World; live: boolean };

export type Live = {
  status: LiveStatus;
  /** Every event the page knows, newest first. */
  events: LiveEvent[];
  /** The events of the latest arrival, by key. */
  fresh: Set<string>;
  /** The swarm as the page's last read of the index had it, with every event since applied. */
  world: World;
  /** The events since that read, oldest first. */
  since: LiveEvent[];
  /** The events the read's hourly counts don't hold yet, oldest first: those after the last clock tick it had seen. */
  untimed: LiveEvent[];
  /** The titles of accepted work the page's document left out, by id, once it has read them (LiveSwarm's titlesUrl). */
  titles: ReadonlyMap<string, string>;
  /** Calls f with each arrival from now on; returns how to stop. */
  listen: (f: (a: Arrival) => void) => () => void;
};

export const LiveContext = createContext<Live | null>(null);

/** The live swarm around a component, or null outside one: a component then reads the index on its own. */
export const useLive = () => useContext(LiveContext);

