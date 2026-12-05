import { Timestamp } from "@afluem/react";
import { stamp } from "./messages-model.ts";

/** A moment as the console prints it, "11-30 14:28:40" by default, that tells its UTC date, local time and age on hover; "-" when there is none. */
export const when = (iso?: string, shown?: string) =>
  iso ? <Timestamp value={iso}>{shown ?? stamp(iso)}</Timestamp> : "-";
