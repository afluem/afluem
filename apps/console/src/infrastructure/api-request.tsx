import { type ApiRequest, IconButton, RequestSheet, useShortcut } from "@afluem/react";
import { Code } from "lucide-react";
import { useState } from "react";

/** The code button of a page header and the `.` key: the API requests behind the view, as curl. */
export function ApiRequestButton({ requests }: { requests: ApiRequest[] }) {
  const [open, setOpen] = useState(false);
  useShortcut({
    keys: ".",
    description: "Show the API request",
    group: "Page",
    run: () => setOpen(true),
  });
  return (
    <>
      <IconButton label="Show the API request for this view" onClick={() => setOpen(true)}>
        <Code size={16} aria-hidden />
      </IconButton>
      <RequestSheet
        open={open}
        onOpenChange={setOpen}
        requests={requests}
        origin={window.location.origin}
      />
    </>
  );
}
