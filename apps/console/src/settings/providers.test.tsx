import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test, vi } from "vitest";
import { listProviderConnections, resetProviders } from "../api/mock/providers.ts";
import { fixClock, NOW, wrap } from "../testing.tsx";
import { ProviderPage } from "./provider.tsx";
import { ConnectProviderPage } from "./provider-connect.tsx";
import { ProvidersPage } from "./providers.tsx";

fixClock(resetProviders);

const now = NOW.getTime() / 1000;

test("Providers lists one row per region with its account health", async () => {
  const onNavigate = vi.fn();
  wrap(<ProvidersPage search={{}} onSearchChange={() => {}} onNavigate={onNavigate} />);
  const table = screen.getByRole("table", { name: "Provider connections" });
  const east = (await within(table).findByText("us-east-1")).closest("tr");
  expect(east?.textContent).toContain("Amazon SES");
  expect(east?.textContent).toContain("123456789012");
  expect(east?.textContent).toContain("Production");
  expect(east?.textContent).toContain("2 s");
  expect(within(table).getByText("eu-west-1").closest("tr")?.textContent).toContain("Sandbox");
  const health = screen.getByRole("table", { name: "Account health by region" });
  expect(within(health).getByText("1.2%")).toBeTruthy();
  expect(within(health).getByText("16,432 of 100,000, 50/s")).toBeTruthy();
  fireEvent.keyDown(document.body, { key: "c" });
  expect(onNavigate).toHaveBeenCalledWith("/settings/providers/connect");
});

test("Connect a provider goes from access to the first event, one step at a time", async () => {
  wrap(<ConnectProviderPage search={{}} />);
  expect(await screen.findByText(/^afl-ext-/)).toBeTruthy();
  fireEvent.change(screen.getByRole("textbox", { name: /Role ARN/ }), {
    target: { value: "arn:aws:iam::210987654321:role/afluem-observe" },
  });
  fireEvent.change(screen.getByRole("textbox", { name: /Regions/ }), {
    target: { value: "us-east-1, eu-west-1" },
  });
  fireEvent.click(screen.getByRole("button", { name: "Verify access" }));

  expect(
    await screen.findByText(
      "ses:GetConfigurationSetEventDestinations is denied in us-east-1, eu-west-1",
    ),
  ).toBeTruthy();
  expect(screen.getByText("1 permission denied")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Continue to discovery" })).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "Verify again" }));

  fireEvent.click(await screen.findByRole("button", { name: "Continue to discovery" }));
  const identities = await screen.findByRole("table", { name: "Identities" });
  expect(within(identities).getAllByText("example.net")).toHaveLength(2);
  expect(screen.getByText("billing@example.net sends without a configuration set.")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Continue to the event stream" }));

  expect(screen.getByRole("checkbox", { name: /prod-transactional/ })).toHaveProperty(
    "checked",
    true,
  );
  expect(screen.getByRole("checkbox", { name: /staging/ })).toHaveProperty("checked", false);
  expect(screen.getByRole("textbox", { name: /Queue URL/ })).toHaveProperty(
    "value",
    "https://sqs.us-east-1.amazonaws.com/210987654321/afluem-ses-events",
  );
  fireEvent.click(screen.getByRole("button", { name: "Connect the event stream" }));

  expect(await screen.findByText("Not yet")).toBeTruthy();
  expect(screen.getByText("Send one through the mailbox simulator")).toBeTruthy();
  const events = await screen.findByRole("table", { name: "First events" }, { timeout: 5000 });
  expect(within(events).getByText("success@simulator.amazonses.com")).toBeTruthy();
  expect(screen.getByRole("link", { name: "Open Overview" })).toBeTruthy();
  expect(
    listProviderConnections({}, now, true).data.filter((r) => r.account_id === "210987654321"),
  ).toHaveLength(2);
}, 10_000);

test("Disconnect stays disabled until the account ID matches, then removes the connection", async () => {
  const onNavigate = vi.fn();
  wrap(<ProviderPage id="prv_01" onNavigate={onNavigate} />);
  await screen.findByRole("heading", { level: 1, name: "Amazon SES, 123456789012" });
  expect(screen.getByRole("button", { name: "Set up sending" })).toHaveProperty("disabled", true);
  expect(screen.getByText("Needs production access in eu-west-1.")).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "Disconnect" }));
  const dialog = await screen.findByRole("dialog");
  const confirm = within(dialog).getByRole("button", { name: "Disconnect" });
  const field = within(dialog).getByRole("textbox", { name: "Type 123456789012 to confirm" });
  expect(confirm).toHaveProperty("disabled", true);
  fireEvent.change(field, { target: { value: "210987654321" } });
  expect(confirm).toHaveProperty("disabled", true);
  fireEvent.change(field, { target: { value: "123456789012" } });
  expect(confirm).toHaveProperty("disabled", false);
  fireEvent.click(confirm);
  await waitFor(() => expect(onNavigate).toHaveBeenCalledWith("/settings/providers"));
  expect(listProviderConnections({}, now, true).total).toBe(0);
});

test("Verify now adds a passing run to the permission checks", async () => {
  wrap(<ProviderPage id="prv_01" onNavigate={() => {}} />);
  await screen.findByText("ses:GetConfigurationSetEventDestinations denied");
  const before = screen.getAllByText("8 of 8 passed").length;
  fireEvent.click(screen.getByRole("button", { name: "Verify now" }));
  await waitFor(() => expect(screen.getAllByText("8 of 8 passed")).toHaveLength(before + 1));
});
