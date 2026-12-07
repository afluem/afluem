import assert from "node:assert/strict";
import { test } from "node:test";
import sgClient, { Client } from "@sendgrid/client";
import { EventWebhook, EventWebhookHeader } from "@sendgrid/eventwebhook";
import sgMail, { type ClientResponse, MailService, type ResponseError } from "@sendgrid/mail";
import { instance, UUID } from "./instance.ts";

const afluem = instance();
const from = { email: `billing@${afluem.domain}`, name: "Acme" };

/** A mail service and a client with only the base URL and the key changed. */
function sendgrid(key: string) {
  const client = new Client();
  client.setApiKey(key);
  client.setDefaultRequest("baseUrl", afluem.baseURL);
  const mail = new MailService();
  mail.setClient(client);
  return { mail, client };
}

/** The error a call rejects with, in SendGrid's shape. */
async function rejection(call: Promise<unknown>): Promise<ResponseError> {
  try {
    await call;
  } catch (error) {
    return error as ResponseError;
  }
  assert.fail("the call succeeded");
}

function firstError(error: ResponseError) {
  const body = error.response.body as unknown as {
    errors: { message: string; field: string | null; help: string | null }[];
  };
  assert.equal(body.errors.length, 1);
  const [first] = body.errors;
  assert.ok(first);
  return first;
}

test("the default mail service sends once its client takes the base URL", async () => {
  sgClient.setApiKey(afluem.sendingKey);
  sgClient.setDefaultRequest("baseUrl", afluem.baseURL);
  sgMail.setClient(sgClient);
  const [response] = await sgMail.send({
    to: "ana@example.org",
    cc: "bia@example.org",
    from,
    replyTo: "help@example.com",
    subject: "Receipt",
    text: "Paid.",
    html: "<p>Paid.</p>",
    headers: { "X-Invoice": "42" },
    categories: ["receipt"],
    customArgs: { order: "42" },
    attachments: [
      {
        content: Buffer.from("paid").toString("base64"),
        filename: "receipt.txt",
        type: "text/plain",
      },
    ],
  });
  assert.equal(response.statusCode, 202);
  const id = String(response.headers["x-message-id"]);
  assert.match(id, UUID);

  const [read, message] = await sendgrid(afluem.adminKey).client.request({
    method: "GET",
    url: `/v3/messages/${id}`,
  });
  assert.equal(read.statusCode, 200);
  assert.equal(message.msg_id, id);
  assert.equal(message.subject, "Receipt");
  assert.equal(message.status, "processed");
});

test("sendMultiple and an array send one message per recipient", async () => {
  const { mail } = sendgrid(afluem.sendingKey);
  const [multiple] = await mail.sendMultiple({
    to: ["ana@example.org", "bia@example.org"],
    from,
    subject: "Digest for -name-",
    text: "News for -name-.",
    substitutions: { "-name-": "you" },
  });
  assert.equal(multiple.statusCode, 202);
  const both = (await mail.send([
    { to: "ana@example.org", from, subject: "One", text: "1" },
    { to: "tiago.ferraz@example.org", from, subject: "Two", text: "2" },
  ])) as unknown as [ClientResponse, unknown][];
  assert.deepEqual(
    both.map(([r]) => r.statusCode),
    [202, 202],
  );
  const sandbox = await mail.send({
    to: "ana@example.org",
    from,
    subject: "Check",
    text: "x",
    mailSettings: { sandboxMode: { enable: true } },
  });
  assert.equal(sandbox[0].statusCode, 200);
});

test("errors arrive in SendGrid's shape and statuses", async () => {
  const sending = sendgrid(afluem.sendingKey);
  const invalid = await rejection(
    sending.mail.send({ to: "nobody", from, subject: "x", text: "x" }),
  );
  assert.equal(invalid.code, 400);
  assert.equal(firstError(invalid).field, "personalizations.0.to.0.email");

  const template = await rejection(
    sending.mail.send({ to: "ana@example.org", from, templateId: "d-123" }),
  );
  assert.equal(template.code, 400);
  assert.equal(firstError(template).field, "template_id");
  assert.match(firstError(template).message, /\/docs\/guides\/compatibility\//);

  const wrongKey = await rejection(
    sendgrid("SG.wrong").mail.send({ to: "ana@example.org", from, subject: "x", text: "x" }),
  );
  assert.equal(wrongKey.code, 401);

  const restricted = await rejection(
    sending.client.request({ method: "GET", url: "/v3/suppression/bounces" }),
  );
  assert.equal(restricted.code, 403);

  const unsupported = await rejection(
    sendgrid(afluem.adminKey).client.request({ method: "GET", url: "/v3/templates" }),
  );
  assert.equal(unsupported.code, 501);
  assert.match(firstError(unsupported).help ?? "", /\/docs\/guides\/compatibility\/$/);

  const limited = sendgrid(afluem.limitedKey).mail;
  await limited.send({ to: "ana@example.org", from, subject: "x", text: "x" });
  const second = await rejection(
    limited.send({ to: "ana@example.org", from, subject: "x", text: "x" }),
  );
  assert.equal(second.code, 429);
  assert.ok(Number((second.response.headers as Record<string, string>)["retry-after"]) > 0);
});

test("suppression lists read and change Afluem's records", async () => {
  const { client } = sendgrid(afluem.adminKey);
  const [added] = await client.request({
    method: "POST",
    url: "/v3/asm/suppressions/global",
    body: { recipient_emails: ["tiago.ferraz@example.org"] },
  });
  assert.equal(added.statusCode, 201);
  const [, global] = await client.request({
    method: "GET",
    url: "/v3/asm/suppressions/global/tiago.ferraz@example.org",
  });
  assert.equal(global.recipient_email, "tiago.ferraz@example.org");
  const [, unsubscribes] = await client.request({
    method: "GET",
    url: "/v3/suppression/unsubscribes",
  });
  assert.ok(
    (unsubscribes as { email: string }[]).some((u) => u.email === "tiago.ferraz@example.org"),
  );
  const [removed] = await client.request({
    method: "DELETE",
    url: "/v3/asm/suppressions/global/tiago.ferraz@example.org",
  });
  assert.equal(removed.statusCode, 204);
  const [, bounces] = await client.request({ method: "GET", url: "/v3/suppression/bounces" });
  assert.deepEqual(bounces, []);
});

test("a webhook verifies with @sendgrid/eventwebhook", () => {
  const { webhook } = afluem;
  const verifier = new EventWebhook();
  const key = verifier.convertPublicKeyToECDSA(webhook.secret);
  const signature = webhook.headers[EventWebhookHeader.SIGNATURE().toLowerCase()] ?? "";
  const timestamp = webhook.headers[EventWebhookHeader.TIMESTAMP().toLowerCase()] ?? "";
  assert.ok(verifier.verifySignature(key, webhook.body, signature, timestamp));
  assert.equal(
    verifier.verifySignature(
      key,
      webhook.body.replace("delivered", "bounce"),
      signature,
      timestamp,
    ),
    false,
  );
  const [event] = JSON.parse(webhook.body) as {
    event: string;
    sg_message_id: string;
    email: string;
  }[];
  assert.equal(event?.event, "delivered");
  assert.equal(event?.sg_message_id, webhook.messageId);
  assert.equal(event?.email, "ana@example.org");
});
