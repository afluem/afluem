import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { expect, test } from "vitest";
import { listApiKeys, resetApiKeys } from "../api/mock/api-keys.ts";
import { fixClock, wrap } from "../testing.tsx";
import { ApiKeysPage } from "./api-keys.tsx";

fixClock(resetApiKeys);

test("API keys lists each key by prefix, never by secret, and marks revoked ones", async () => {
  wrap(<ApiKeysPage />);
  const table = screen.getByRole("table", { name: "API keys" });
  const billing = (await within(table).findByText("prod-billing")).closest("tr");
  expect(billing?.textContent).toContain("afl_b3l9g6vx_...");
  expect(billing?.textContent).toContain("Active");
  const legacy = within(table).getByText("legacy-billing").closest("tr");
  expect(legacy?.textContent).toContain("Revoked");
  expect(within(legacy as HTMLElement).queryByRole("button", { name: "Revoke" })).toBeNull();
});

test("Create key shows the whole key once and lists the new key by prefix", async () => {
  wrap(<ApiKeysPage />);
  await screen.findByText("prod-billing");
  fireEvent.click(screen.getByRole("button", { name: "Create key" }));
  fireEvent.change(await screen.findByRole("textbox", { name: /Name/ }), {
    target: { value: "  invoices " },
  });
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Create key" }));
  const dialog = await screen.findByRole("dialog", { name: "API key invoices created" });
  const created = listApiKeys().data[0];
  expect(created?.name).toBe("invoices");
  const secret = within(dialog).getByText(new RegExp(`^${created?.prefix}_[A-Za-z0-9_-]{43}$`));
  const table = screen.getByRole("table", { name: "API keys", hidden: true });
  await waitFor(() => expect(within(table).getByText("invoices")).toBeTruthy());
  expect(table.textContent).not.toContain(secret.textContent);
});

test("Revoke asks first, then marks the key revoked", async () => {
  wrap(<ApiKeysPage />);
  const row = (await screen.findByText("staging-app")).closest("tr") as HTMLElement;
  fireEvent.click(within(row).getByRole("button", { name: "Revoke" }));
  const dialog = await screen.findByRole("dialog", { name: "Revoke staging-app?" });
  expect(dialog.textContent).toContain("afl_s2g5p9qa_... get 401");
  fireEvent.click(within(dialog).getByRole("button", { name: "Revoke key" }));
  await waitFor(() => expect(row.textContent).toContain("Revoked"));
  expect(
    listApiKeys().data.find((k) => k.id === "00000003-0000-7000-8000-0000000000a1")?.revoked_at,
  ).toBeTruthy();
});

test("Create key refuses a blank name", async () => {
  wrap(<ApiKeysPage />);
  await screen.findByText("prod-billing");
  fireEvent.click(screen.getByRole("button", { name: "Create key" }));
  fireEvent.change(await screen.findByRole("textbox", { name: /Name/ }), {
    target: { value: "   " },
  });
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Create key" }));
  expect(await screen.findByText("name must be 1 to 64 characters")).toBeTruthy();
});

test("Limit sets and removes a key's hourly limit", async () => {
  wrap(<ApiKeysPage />);
  const row = (await screen.findByText("prod-renewals")).closest("tr") as HTMLElement;
  expect(row.textContent).toContain("20,000/h");
  fireEvent.click(within(row).getByRole("button", { name: "Limit" }));
  const dialog = await screen.findByRole("dialog", { name: "Hourly limit of prod-renewals" });
  const input = within(dialog).getByRole("spinbutton", { name: /Messages per hour/ });
  expect(input).toHaveProperty("value", "20000");
  fireEvent.change(input, { target: { value: "500" } });
  fireEvent.click(within(dialog).getByRole("button", { name: "Save limit" }));
  await waitFor(() => expect(row.textContent).toContain("500/h"));
  expect(
    listApiKeys().data.find((k) => k.id === "00000005-0000-7000-8000-0000000000a1")
      ?.messages_per_hour,
  ).toBe(500);

  fireEvent.click(within(row).getByRole("button", { name: "Limit" }));
  const again = await screen.findByRole("dialog", { name: "Hourly limit of prod-renewals" });
  fireEvent.change(within(again).getByRole("spinbutton", { name: /Messages per hour/ }), {
    target: { value: "" },
  });
  fireEvent.click(within(again).getByRole("button", { name: "Save limit" }));
  await waitFor(() => expect(row.textContent).toContain("None"));
  expect(
    listApiKeys().data.find((k) => k.id === "00000005-0000-7000-8000-0000000000a1")
      ?.messages_per_hour,
  ).toBeUndefined();
});

test("Create key sets an hourly limit", async () => {
  wrap(<ApiKeysPage />);
  await screen.findByText("prod-billing");
  fireEvent.click(screen.getByRole("button", { name: "Create key" }));
  fireEvent.change(await screen.findByRole("textbox", { name: /Name/ }), {
    target: { value: "newsletter" },
  });
  fireEvent.change(screen.getByRole("spinbutton", { name: /Messages per hour/ }), {
    target: { value: "1000" },
  });
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Create key" }));
  await screen.findByRole("dialog", { name: "API key newsletter created" });
  expect(listApiKeys().data[0]?.messages_per_hour).toBe(1000);
});

test("Create key asks for no permission and shows how to send, never MCP", async () => {
  wrap(<ApiKeysPage />);
  const table = screen.getByRole("table", { name: "API keys" });
  await within(table).findByText("prod-billing");
  expect(within(table).queryByText("Permission")).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: "Create key" }));
  fireEvent.change(await screen.findByRole("textbox", { name: /Name/ }), {
    target: { value: "agent" },
  });
  expect(screen.queryByRole("combobox", { name: /Permission/ })).toBeNull();
  fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Create key" }));
  const dialog = await screen.findByRole("dialog", { name: "API key agent created" });
  const code = () => within(dialog).getByRole("figure").textContent ?? "";
  expect(code()).toContain("/v1/emails");
  expect(code()).toContain("$AFLUEM_API_KEY");
  expect(within(dialog).queryByRole("button", { name: "MCP" })).toBeNull();
  fireEvent.click(within(dialog).getByRole("button", { name: "SMTP" }));
  expect(code()).toContain("Port      587");
});

test("Create key takes full access and the list says which keys have it", async () => {
  wrap(<ApiKeysPage />);
  const table = screen.getByRole("table", { name: "API keys" });
  const lifecycle = (await within(table).findByText("prod-lifecycle")).closest("tr");
  expect(lifecycle?.textContent).toContain("Full access");
  fireEvent.click(screen.getByRole("button", { name: "Create key" }));
  fireEvent.change(await screen.findByRole("textbox", { name: /Name/ }), {
    target: { value: "migration" },
  });
  const dialog = screen.getByRole("dialog");
  fireEvent.click(within(dialog).getByRole("button", { name: "Full access" }));
  expect(dialog.textContent).toContain("Also manages domains and API keys");
  fireEvent.click(within(dialog).getByRole("button", { name: "Create key" }));
  await screen.findByRole("dialog", { name: "API key migration created" });
  expect(listApiKeys().data[0]?.permission).toBe("full_access");
});
