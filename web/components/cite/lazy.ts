"use client";

import { lazy } from "react";

/** The cite sheet, loaded when it opens: React's lazy rather than next/dynamic, which would link the sheet's stylesheet
 * before the first paint of every page that can open it. */
export const CiteSheet = lazy(() => import("./CiteSheet").then((m) => ({ default: m.CiteSheet })));
