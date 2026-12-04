"use client";

import type { ComponentProps } from "react";
import s from "./Share.module.css";
import { SheetFrame } from "./SheetFrame";

const classes = { sheet: s.sheet, head: s.sheetHead, line: s.clipLine, wide: s.wideSheet };

/** The site's modal sheet (SheetFrame) in the look the share stylesheet gives it. */
export function Sheet(props: Omit<ComponentProps<typeof SheetFrame>, "classes">) {
  return <SheetFrame {...props} classes={classes} />;
}
