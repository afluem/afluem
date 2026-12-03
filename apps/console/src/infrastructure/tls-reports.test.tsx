import { fireEvent, screen, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { fixClock, wrap } from "../testing.tsx";
import { TlsReports } from "./tls-reports.tsx";

fixClock();

test("lists each report's policies and marks the sessions that failed TLS", async () => {
  wrap(<TlsReports search={{}} onSearchChange={() => {}} />);
  const table = screen.getByRole("table", { name: "TLS reports" });
  const failed = (await within(table).findByText("certificate-expired")).closest("tr");
  expect(failed?.textContent).toContain("google.com");
  expect(failed?.textContent).toContain("mail.example.com");
  expect(within(table).getAllByText("bounce.example.com").length).toBeGreaterThan(0);
  expect(screen.getByText("4 sessions")).toBeTruthy();
});

test("the range changes the URL", async () => {
  const change = vi.fn();
  wrap(<TlsReports search={{}} onSearchChange={change} />);
  await screen.findAllByText("google.com");
  fireEvent.click(screen.getByRole("button", { name: "30d" }));
  expect(change).toHaveBeenCalledWith({ window: "30d" });
});
