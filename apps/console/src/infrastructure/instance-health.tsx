import { useQuery } from "@tanstack/react-query";
import { CircleArrowUp } from "lucide-react";
import type { CheckStatus, ListenerState } from "../api/index.ts";
import { instanceQuery } from "../queries.ts";
import { megabytes } from "../settings/settings-model.ts";
import { LISTENER_LABEL } from "./copy.ts";
import { formatCount } from "./metric-model.ts";
import { formatAge } from "./overview-model.ts";

const LISTENER_DOT: Record<ListenerState, CheckStatus> = {
  listening: "ok",
  stopped: "warn",
  failed: "fail",
};

/** The instance at the foot of the Infrastructure sidebar: listeners, queue, database size, version. */
export function InstanceHealth() {
  const { data } = useQuery(instanceQuery());
  if (!data) return null;
  const { queue, database } = data;
  return (
    <div className="af-health af-health--foot">
      <header className="min-w-0 gap-2">
        <div className="min-w-0 truncate" title={data.hostname}>
          {data.hostname}
        </div>
        <span className="max-w-18 shrink-0 truncate" title={data.version}>
          {data.version}
        </span>
      </header>
      <ul>
        {data.listeners.map((l) => (
          <li key={l.name}>
            <span className={`af-dot af-dot--${LISTENER_DOT[l.state]}`}>
              {LISTENER_LABEL[l.name]} :{l.port}
            </span>
            <span>{l.state}</span>
          </li>
        ))}
        <li>
          <span className={`af-dot af-dot--${queue.status}`}>Queue</span>
          <span>
            {formatCount(queue.messages)}
            {queue.messages > 0 ? ` / ${formatAge(queue.oldest_seconds)}` : ""}
          </span>
        </li>
        <li>
          <span className="af-dot af-dot--ok">Database</span>
          <span>{megabytes(database.size_bytes)}</span>
        </li>
      </ul>
      {data.latest_version ? (
        <span className="af-health-update">
          <CircleArrowUp size={16} aria-hidden />
          {data.latest_version} available
        </span>
      ) : null}
    </div>
  );
}
