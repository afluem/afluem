import { KeyValue, PageHeader, Status } from "@afluem/react";
import { useQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { ApiError, healthQuery } from "./queries.ts";
import { runtimeConfig } from "./runtime.ts";

function ApiStatus() {
  const health = useQuery(healthQuery);
  if (health.isPending) return <Status status="unknown">Checking</Status>;
  if (health.error instanceof ApiError) {
    return <Status status="fail">Error {health.error.status}</Status>;
  }
  if (health.isError) return <Status status="fail">Unreachable</Status>;
  return <Status status="ok">Serving</Status>;
}

export function Overview() {
  const health = useQuery(healthQuery);
  useEffect(() => {
    document.title = "Overview - afluem";
  }, []);
  return (
    <>
      <PageHeader
        crumbs="Infrastructure"
        title="Overview"
        description="This instance and the API it serves."
      />
      <KeyValue
        wide
        items={[
          {
            label: "API",
            value: (
              <span role="status">
                <ApiStatus />
              </span>
            ),
          },
          { label: "Version", value: health.data?.version ?? "-", mono: true },
          { label: "Public URL", value: runtimeConfig().publicUrl, mono: true },
        ]}
      />
    </>
  );
}
