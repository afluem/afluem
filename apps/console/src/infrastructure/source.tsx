import type { Message } from "../api/index.ts";
import { PROVIDER_LABEL } from "../settings/providers-model.ts";
import { namedByPeople, SOURCE_TYPE_LABEL } from "./copy.ts";
import { dash } from "./placeholder.tsx";

export const observedName = (m: Message) =>
  m.observed ? `${PROVIDER_LABEL[m.observed.provider]}, ${m.observed.region}` : undefined;

export function SourceText({
  m,
  muted = false,
  titled = false,
}: {
  m: Message;
  muted?: boolean;
  titled?: boolean;
}) {
  if (m.source) {
    const classes = [namedByPeople(m.source.type) ? "" : "af-mono", muted ? "af-muted" : ""]
      .filter(Boolean)
      .join(" ");
    return (
      <span
        className={classes || undefined}
        title={titled ? SOURCE_TYPE_LABEL[m.source.type] : undefined}
      >
        {m.source.name}
      </span>
    );
  }
  const name = observedName(m);
  if (name) return <span className={muted ? "af-muted" : undefined}>{name}</span>;
  return dash;
}
