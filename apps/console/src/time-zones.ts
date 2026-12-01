const formats = new Map<string, Intl.DateTimeFormat>();

function format(zone: string) {
  let f = formats.get(zone);
  if (!f) {
    f = new Intl.DateTimeFormat("en-US", {
      timeZone: zone,
      hourCycle: "h23",
      year: "numeric",
      month: "2-digit",
      day: "2-digit",
      hour: "2-digit",
      minute: "2-digit",
      second: "2-digit",
    });
    formats.set(zone, f);
  }
  return f;
}

/** Whether the name is an IANA time zone this runtime knows. */
export function isTimeZone(name: string) {
  try {
    format(name);
    return true;
  } catch {
    return false;
  }
}

function offset(ms: number, zone: string) {
  const parts = format(zone).formatToParts(new Date(ms));
  const get = (type: string) => Number(parts.find((p) => p.type === type)?.value ?? 0);
  const wall = Date.UTC(
    get("year"),
    get("month") - 1,
    get("day"),
    get("hour"),
    get("minute"),
    get("second"),
  );
  return wall - Math.floor(ms / 1000) * 1000;
}

/** The instant a clock time happens in a zone; the clock time is written as if it were UTC. */
export function localToUtc(wall: number, zone: string) {
  const first = wall - offset(wall, zone);
  return wall - offset(first, zone);
}

export interface LocalSend {
  at: number;
  zone: string;
}

/**
 * The first and last send of a clock time across zones, with UTC for people without one.
 * Absent when nobody gets it.
 */
export function localSends(
  sendAt: string,
  zones: string[],
  zoneless: boolean,
): { first: LocalSend; last: LocalSend } | undefined {
  const wall = Date.parse(sendAt);
  const all = [...zones, ...(zoneless ? ["UTC"] : [])].map((zone) => ({
    zone,
    at: localToUtc(wall, zone),
  }));
  if (all.length === 0) return undefined;
  const sorted = all.sort((a, b) => a.at - b.at || a.zone.localeCompare(b.zone));
  return { first: sorted[0] as LocalSend, last: sorted[sorted.length - 1] as LocalSend };
}
