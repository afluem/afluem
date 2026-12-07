import { render, screen } from "@testing-library/react";
import { expect, test } from "vitest";
import type { Message } from "../api/index.ts";
import { STATUS_KIND, STATUS_WORD } from "./messages-model.ts";
import { SourceText } from "./source.tsx";

const base: Message = {
  id: "msg_x",
  created_at: "2026-12-01T10:00:00Z",
  from: "billing@example.com",
  to: "ana@example.net",
  subject: "Invoice",
  mailbox: { id: "gmail", label: "Gmail" },
  status: "sent",
};

test("a message read from a mailbox names the mailbox and region, and a sent one reads Sent", () => {
  render(<SourceText m={{ ...base, observed: { provider: "amazon_ses", region: "us-east-1" } }} />);
  expect(screen.getByText("Amazon SES, us-east-1")).toBeTruthy();
  expect(STATUS_WORD[base.status]).toBe("Sent");
  expect(STATUS_KIND[base.status]).toBe("info");
});

test("a message sent by the instance names its source, and one with neither shows a dash", () => {
  const { unmount } = render(
    <SourceText
      m={{
        ...base,
        source: {
          type: "api_key",
          id: "00000001-0000-7000-8000-0000000000a1",
          name: "prod-billing",
        },
      }}
    />,
  );
  expect(screen.getByText("prod-billing").className).toContain("af-mono");
  unmount();
  render(<SourceText m={base} />);
  expect(screen.getByText("-")).toBeTruthy();
});
