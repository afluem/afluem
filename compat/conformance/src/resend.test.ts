import assert from "node:assert/strict";
import { test } from "node:test";
import { Resend } from "resend";
import { instance, UUID } from "./instance.ts";

const afluem = instance();
process.env.RESEND_BASE_URL = afluem.baseURL;
const from = `Acme <billing@${afluem.domain}>`;

test("emails.send queues an email that emails.get reads", async () => {
  const { data, error } = await new Resend(afluem.sendingKey).emails.send({
    from,
    to: ["ana@example.org"],
    cc: "bia@example.org",
    replyTo: "help@example.com",
    subject: "Receipt",
    html: "<p>Paid.</p>",
    text: "Paid.",
    headers: { "X-Invoice": "42" },
    tags: [{ name: "kind", value: "receipt" }],
    attachments: [{ filename: "receipt.txt", content: Buffer.from("paid") }],
  });
  assert.equal(error, null);
  assert.match(data?.id ?? "", UUID);

  const got = await new Resend(afluem.adminKey).emails.get(data?.id ?? "");
  assert.equal(got.error, null);
  assert.equal(got.data?.object, "email");
  assert.equal(got.data?.subject, "Receipt");
  assert.equal(got.data?.from, from);
  assert.deepEqual(got.data?.to, ["ana@example.org"]);
  assert.deepEqual(got.data?.cc, ["bia@example.org"]);
  assert.equal(got.data?.last_event, "queued");
});

test("an idempotency key answers the first send again", async () => {
  const resend = new Resend(afluem.sendingKey);
  const email = { from, to: "ana@example.org", subject: "Order 42", text: "Shipped." };
  const first = await resend.emails.send(email, { idempotencyKey: "order-42" });
  const again = await resend.emails.send(email, { idempotencyKey: "order-42" });
  assert.equal(first.error, null);
  assert.equal(again.data?.id, first.data?.id);
  const other = await resend.emails.send(
    { ...email, text: "Lost." },
    { idempotencyKey: "order-42" },
  );
  assert.equal(other.error?.name, "invalid_idempotent_request");
  assert.equal(other.error?.statusCode, 409);
});

test("batch.send queues each email, and permissive validation reports the refused ones", async () => {
  const resend = new Resend(afluem.sendingKey);
  const ok = { from, to: "ana@example.org", subject: "Digest", text: "News." };
  const strict = await resend.batch.send([ok, { ...ok, to: "bia@example.org" }]);
  assert.equal(strict.error, null);
  assert.equal(strict.data?.data.length, 2);

  const permissive = await resend.batch.send([ok, { ...ok, to: "nobody" }], {
    batchValidation: "permissive",
  });
  assert.equal(permissive.error, null);
  assert.equal(permissive.data?.data.length, 1);
  assert.equal(permissive.data?.errors[0]?.index, 1);
});

test("domains create, get, list and verify as the key's owner", async () => {
  const resend = new Resend(afluem.adminKey);
  const created = await resend.domains.create({ name: "news.example.com" });
  assert.equal(created.error, null);
  assert.equal(created.data?.status, "not_started");
  assert.ok((created.data?.records.length ?? 0) > 0);
  const id = created.data?.id ?? "";

  const got = await resend.domains.get(id);
  assert.equal(got.data?.name, "news.example.com");
  const list = await resend.domains.list();
  assert.ok(list.data?.data.some((d) => d.id === id));
  const verified = await resend.domains.verify(id);
  assert.equal(verified.data?.id, id);

  const removed = await resend.domains.remove(id);
  assert.equal(removed.error?.name, "not_implemented");
  assert.equal(removed.error?.statusCode, 501);

  const member = await new Resend(afluem.memberKey).domains.create({ name: "shop.example.com" });
  assert.equal(member.error?.name, "invalid_access");
});

test("apiKeys create, list and remove a key that then stops working", async () => {
  const resend = new Resend(afluem.memberKey);
  const created = await resend.apiKeys.create({ name: "ci" });
  assert.equal(created.error, null);
  assert.match(created.data?.token ?? "", /^afl_/);
  const list = await resend.apiKeys.list();
  assert.ok(list.data?.data.some((k) => k.id === created.data?.id));
  const removed = await resend.apiKeys.remove(created.data?.id ?? "");
  assert.equal(removed.error, null);

  const revoked = await new Resend(created.data?.token).emails.send({
    from,
    to: "ana@example.org",
    subject: "x",
    text: "x",
  });
  assert.equal(revoked.error?.name, "invalid_api_key");
});

test("errors arrive in Resend's shape", async () => {
  const invalid = await new Resend(afluem.sendingKey).emails.send({
    from,
    to: "ana@example.org",
    subject: "",
    text: "x",
  });
  assert.equal(invalid.error?.name, "validation_error");
  assert.equal(invalid.error?.statusCode, 422);

  const wrongKey = await new Resend("re_123").emails.send({
    from,
    to: "ana@example.org",
    subject: "x",
    text: "x",
  });
  assert.equal(wrongKey.error?.name, "invalid_api_key");
  assert.equal(wrongKey.error?.statusCode, 403);

  const restricted = await new Resend(afluem.sendingKey).domains.list();
  assert.equal(restricted.error?.name, "restricted_api_key");

  const unsupported = await new Resend(afluem.adminKey).contacts.list({ audienceId: "news" });
  assert.equal(unsupported.error?.statusCode, 501);
  assert.match(unsupported.error?.message ?? "", /\/docs\/guides\/compatibility\//);

  const limited = new Resend(afluem.limitedKey);
  const first = await limited.emails.send({ from, to: "ana@example.org", subject: "x", text: "x" });
  assert.equal(first.error, null);
  const second = await limited.emails.send({
    from,
    to: "ana@example.org",
    subject: "x",
    text: "x",
  });
  assert.equal(second.error?.name, "rate_limit_exceeded");
  assert.equal(second.error?.statusCode, 429);
  assert.ok(Number(second.headers?.["retry-after"]) > 0);
});

test("a webhook verifies with resend.webhooks.verify", () => {
  const { webhook } = afluem;
  const resend = new Resend(afluem.adminKey);
  const headers = {
    id: webhook.headers["svix-id"] ?? "",
    timestamp: webhook.headers["svix-timestamp"] ?? "",
    signature: webhook.headers["svix-signature"] ?? "",
  };
  const event = resend.webhooks.verify({
    payload: webhook.body,
    headers,
    webhookSecret: webhook.secret,
  });
  assert.equal(event.type, "email.delivered");
  assert.equal((event.data as { email_id: string }).email_id, webhook.messageId);
  assert.throws(() =>
    resend.webhooks.verify({
      payload: webhook.body.replace("delivered", "bounced"),
      headers,
      webhookSecret: webhook.secret,
    }),
  );
});
