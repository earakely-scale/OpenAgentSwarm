"use client";

import { useReadAgain } from "./useReadAgain";

/** Has the page read again every `seconds` while it's mounted, for a part of it that couldn't be read and says so. */
export function ReadsAgain({ seconds = 30 }: { seconds?: number }) {
  useReadAgain(seconds);
  return null;
}
