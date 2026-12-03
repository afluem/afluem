import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { getBrand } from "../api/mock/brand.ts";
import { resetMtaSts } from "../api/mock/settings.ts";
import { fixClock, wrap } from "../testing.tsx";
import { BrandSettingsPage } from "./brand.tsx";
import { InstanceSettingsPage } from "./instance.tsx";
import { SendingLimitsPage } from "./sending-limits.tsx";

fixClock(resetMtaSts);

test("Instance shows each listener with its TLS and authentication", async () => {
  wrap(<InstanceSettingsPage />);
  const table = screen.getByRole("table", { name: "Listeners" });
  const row = (await within(table).findByText("0.0.0.0:587")).closest("tr");
  expect(row?.textContent).toContain("STARTTLS required");
  expect(row?.textContent).toContain("Required");
  expect(screen.getAllByText("mail.example.com")).toHaveLength(2);
  expect(screen.getByText("Database")).toBeTruthy();
  expect(screen.getByText("afluem")).toBeTruthy();
  expect(screen.getByText("1840 MB")).toBeTruthy();
  expect(screen.getByText("Testing")).toBeTruthy();
  expect(
    screen.getByRole("button", { name: "Copy _smtp._tls.mail.example.com TXT value" }),
  ).toBeTruthy();
  expect(screen.getByText(/v=TLSRPTv1; rua=mailto:tlsrpt@mail\.example\.com/)).toBeTruthy();
  expect(
    screen.getByText(/_mta-sts\.mail\.example\.com v=STSv1; id=3f9c2a7d41b0e6c85d12/),
  ).toBeTruthy();
});

test("Instance enforces the MTA-STS policy only after a confirmation, and shows the new id", async () => {
  wrap(<InstanceSettingsPage />);
  fireEvent.click(await screen.findByRole("button", { name: "Enforce" }));
  const dialog = await screen.findByRole("dialog", { name: "Enforce the MTA-STS policy?" });
  expect(dialog.textContent).toContain("TLS reports");
  expect(screen.getByText("Testing")).toBeTruthy();
  fireEvent.click(within(dialog).getByRole("button", { name: "Enforce" }));
  await screen.findByRole("button", { name: "Back to testing" });
  expect(
    screen.getByText(/_mta-sts\.mail\.example\.com v=STSv1; id=8b41e0c6a95d27f3104e/),
  ).toBeTruthy();
});

test("Sending limits marks the provider that is backing off", async () => {
  wrap(<SendingLimitsPage />);
  const table = screen.getByRole("table", { name: "Limits by provider" });
  const row = (await within(table).findByText("Microsoft 365")).closest("tr");
  expect(row?.textContent).toContain("Backing off, 2/min");
  expect(row?.textContent).toContain("421 4.7.28");
  expect(within(table).getAllByText("Normal")).toHaveLength(6);
});

test("Brand saves the logo, color, font and footer address only on Save brand", async () => {
  wrap(<BrandSettingsPage />);
  const address = await screen.findByRole("textbox", { name: /Postal address/ });
  expect(address).toHaveProperty("value", "100 Example Street, Springfield");
  fireEvent.change(address, { target: { value: "200 Example Avenue, Springfield" } });
  fireEvent.change(screen.getByRole("combobox", { name: "Font" }), {
    target: { value: "georgia" },
  });
  expect(getBrand().postal_address).toBe("100 Example Street, Springfield");
  fireEvent.click(screen.getByRole("button", { name: "Save brand" }));
  await waitFor(() =>
    expect(getBrand()).toMatchObject({
      postal_address: "200 Example Avenue, Springfield",
      font: "georgia",
    }),
  );
});

test("Brand refuses a color that is not hex", async () => {
  wrap(<BrandSettingsPage />);
  const color = await screen.findByRole("textbox", { name: /Primary color/ });
  fireEvent.change(color, { target: { value: "blue" } });
  expect(screen.getByText("Write it as #2451b3")).toBeTruthy();
  expect(screen.getByRole("button", { name: "Save brand" })).toHaveProperty("disabled", true);
});
