"use client";

import { useReadAgain } from "./useReadAgain";

/** Has the page read again every `seconds` while it's mounted, for a part of it that says the page does. */
export function ReadsAgain({ seconds = 30 }: { seconds?: number }) {
  useReadAgain(seconds);
  return null;
}
