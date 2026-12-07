import assert from "node:assert/strict";
import { timingSafeEqual } from "node:crypto";
import { test } from "node:test";
import { Errors, type Models, ServerClient } from "postmark";
import { instance, UUID } from "./instance.ts";

const afluem = instance();
const base = new URL(afluem.baseURL);
const options = { useHttps: base.protocol === "https:", requestHost: base.host + base.pathname };
const client = (token: string) => new ServerClient(token, options);
const From = `Acme <billing@${afluem.domain}>`;

async function refused(call: Promise<unknown>): Promise<Errors.PostmarkError> {
  try {
    await call;
  } catch (error) {
    assert.ok(error instanceof Errors.PostmarkError);
    return error;
  }
  assert.fail("the call succeeded");
}

test("sendEmail queues a message that getOutboundMessageDetails reads", async () => {
  const sent = await client(afluem.sendingKey).sendEmail({
    From,
    To: "Ana <ana@example.org>",
    Cc: "bia@example.org",
    ReplyTo: "help@example.com",
    Subject: "Receipt",
    HtmlBody: "<p>Paid.</p>",
    TextBody: "Paid.",
    Tag: "receipt",
    Metadata: { order: "42" },
    TrackOpens: true,
    MessageStream: "outbound",
    Headers: [{ Name: "X-Invoice", Value: "42" }],
    Attachments: [
      {
        Name: "receipt.txt",
        Content: Buffer.from("paid").toString("base64"),
        ContentType: "text/plain",
        ContentID: null,
      },
    ],
  });
  assert.equal(sent.ErrorCode, 0);
  assert.equal(sent.Message, "OK");
  assert.equal(sent.To, "Ana <ana@example.org>");
  assert.match(sent.MessageID, UUID);
  assert.ok(!Number.isNaN(Date.parse(sent.SubmittedAt)));

  const got = await client(afluem.adminKey).getOutboundMessageDetails(sent.MessageID);
  assert.equal(got.MessageID, sent.MessageID);
  assert.equal(got.Subject, "Receipt");
  assert.equal(got.Status, "Queued");
  assert.equal(got.MessageStream, "outbound");
  assert.deepEqual(got.To, [{ Email: "ana@example.org", Name: "Ana" }]);
  assert.deepEqual(got.Cc, [{ Email: "bia@example.org", Name: "" }]);
});

test("sendEmailBatch answers one result per message", async () => {
  const ok = { From, To: "ana@example.org", Subject: "Digest", TextBody: "News." };
  const results = await client(afluem.sendingKey).sendEmailBatch([
    ok,
    { ...ok, To: "nobody" },
    { ...ok, To: "bia@example.org" },
  ]);
  assert.deepEqual(
    results.map((r) => r.ErrorCode),
    [0, 300, 0],
  );
  assert.match(results[0]?.MessageID ?? "", UUID);
});

test("errors arrive as the Postmark library's error classes", async () => {
  const invalid = await refused(
    client(afluem.sendingKey).sendEmail({ From, To: "ana@example.org", Subject: "x" }),
  );
  assert.ok(invalid instanceof Errors.InvalidEmailRequestError);
  assert.equal(invalid.code, 300);
  assert.equal(invalid.statusCode, 422);

  const wrongToken = await refused(
    client("POSTMARK_API_TEST").sendEmail({
      From,
      To: "ana@example.org",
      Subject: "x",
      TextBody: "x",
    }),
  );
  assert.ok(wrongToken instanceof Errors.InvalidAPIKeyError);
  assert.equal(wrongToken.code, 10);

  const restricted = await refused(client(afluem.sendingKey).getOutboundMessageDetails("x"));
  assert.ok(restricted instanceof Errors.InvalidAPIKeyError);

  const stream = await refused(
    client(afluem.sendingKey).sendEmail({
      From,
      To: "ana@example.org",
      Subject: "x",
      TextBody: "x",
      MessageStream: "broadcast",
    }),
  );
  assert.ok(stream instanceof Errors.ApiInputError);
  assert.equal(stream.code, 1235);

  const unsupported = await refused(client(afluem.adminKey).getBounces());
  assert.equal(unsupported.statusCode, 501);
  assert.match(unsupported.message, /\/docs\/guides\/compatibility\//);

  const limited = client(afluem.limitedKey);
  const message = { From, To: "ana@example.org", Subject: "x", TextBody: "x" };
  assert.equal((await limited.sendEmail(message)).ErrorCode, 0);
  const second = await refused(limited.sendEmail(message));
  assert.ok(second instanceof Errors.RateLimitExceededError);
  assert.equal(second.statusCode, 429);
});

test("a webhook carries the endpoint's basic auth credentials and a Postmark record", () => {
  const { webhook } = afluem;
  const expected = Buffer.from(`Basic ${Buffer.from(webhook.secret).toString("base64")}`);
  const received = Buffer.from(webhook.headers.authorization ?? "");
  assert.ok(received.length === expected.length && timingSafeEqual(received, expected));

  const record = JSON.parse(webhook.body) as Models.DeliveryWebhook;
  assert.equal(record.RecordType, "Delivery");
  assert.equal(record.MessageID, webhook.messageId);
  assert.equal(record.Recipient, "ana@example.org");
  assert.equal(record.MessageStream, "outbound");
  assert.ok(!Number.isNaN(Date.parse(record.DeliveredAt)));
});
