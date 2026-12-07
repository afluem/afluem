import assert from "node:assert/strict";
import { createHmac } from "node:crypto";
import { test } from "node:test";
import Mailgun from "mailgun.js";
import { instance } from "./instance.ts";

const afluem = instance();
const client = (key: string) =>
  new Mailgun(FormData).client({ username: "api", key, url: afluem.baseURL });
const domain = afluem.domain;
const from = `Acme <billing@${domain}>`;
const MESSAGE_ID = /^<[^<>@\s]+@[^<>@\s]+>$/;

interface MailgunError {
  type: string;
  status: number;
  details: string;
}

async function refused(call: Promise<unknown>): Promise<MailgunError> {
  try {
    await call;
  } catch (error) {
    const e = error as MailgunError;
    assert.equal(e.type, "MailgunAPIError");
    return e;
  }
  assert.fail("the call succeeded");
}

test("messages.create queues a message that events.get reads by its id", async () => {
  const sent = await client(afluem.sendingKey).messages.create(domain, {
    from,
    to: ["Ana <ana@example.org>"],
    cc: "bia@example.org",
    subject: "Receipt",
    text: "Paid.",
    html: '<p>Paid.</p><img src="cid:logo.png">',
    "h:Reply-To": "help@example.com",
    "h:X-Invoice": "42",
    "v:order": "42",
    "o:tag": ["receipt"],
    "o:tracking": true,
    attachment: [{ filename: "receipt.txt", data: Buffer.from("paid") }],
    inline: [{ filename: "logo.png", data: Buffer.from("png") }],
  });
  assert.equal(sent.status, 200);
  assert.equal(sent.message, "Queued. Thank you.");
  assert.match(sent.id ?? "", MESSAGE_ID);

  const id = (sent.id ?? "").slice(1, -1);
  const events = await client(afluem.adminKey).events.get(domain, {
    "message-id": id,
    event: "accepted",
  });
  assert.equal(events.items.length, 2);
  const recipients = events.items.map((e) => e.recipient).sort();
  assert.deepEqual(recipients, ["ana@example.org", "bia@example.org"]);
  const [first] = events.items;
  assert.equal(first?.event, "accepted");
  assert.equal(first?.message.headers["message-id"], id);
  assert.equal(first?.message.headers.subject, "Receipt");
  assert.ok(events.pages.next?.url.includes("/compat/mailgun/v3/"));
});

test("recipient-variables send one message to each recipient, as Mailgun's batch sending", async () => {
  const sent = await client(afluem.sendingKey).messages.create(domain, {
    from,
    to: ["ana@example.org", "bia@example.org"],
    subject: "Hi %recipient.name%",
    text: "Your order is %recipient.order%.",
    "recipient-variables": JSON.stringify({
      "ana@example.org": { name: "Ana", order: 1 },
      "bia@example.org": { name: "Bia", order: 2 },
    }),
  });
  assert.equal(sent.status, 200);
  const events = await client(afluem.adminKey).events.get(domain, {
    recipient: "bia@example.org",
    event: "accepted",
  });
  assert.ok(events.items.some((e) => e.message.headers.subject === "Hi Bia"));
  assert.ok(events.items.every((e) => e.message.headers.subject !== "Hi Ana"));
});

test("messages.create sends a MIME message as written", async () => {
  const message = [
    `From: ${from}`,
    "To: ana@example.org",
    "Subject: Raw",
    `Message-ID: <raw-1@${domain}>`,
    "",
    "Paid.",
  ].join("\r\n");
  const sent = await client(afluem.sendingKey).messages.create(domain, {
    to: "ana@example.org",
    message,
  });
  assert.equal(sent.status, 200);
  assert.equal(sent.id, `<raw-1@${domain}>`);
});

test("errors carry Mailgun's statuses and message", async () => {
  const missing = await refused(
    client(afluem.sendingKey).messages.create(domain, { from, subject: "No one", text: "x" }),
  );
  assert.equal(missing.status, 400);
  assert.match(missing.details, /to parameter is missing/);

  const wrongKey = await refused(
    client("key-0000").messages.create(domain, { from, to: "ana@example.org", text: "x" }),
  );
  assert.equal(wrongKey.status, 401);

  const otherDomain = await refused(
    client(afluem.sendingKey).messages.create("example.net", {
      from,
      to: "ana@example.org",
      text: "x",
    }),
  );
  assert.equal(otherDomain.status, 404);
  assert.match(otherDomain.details, /Domain not found: example.net/);

  const restricted = await refused(client(afluem.sendingKey).events.get(domain));
  assert.equal(restricted.status, 403);

  const template = await refused(
    client(afluem.sendingKey).messages.create(domain, {
      from,
      to: "ana@example.org",
      subject: "Welcome",
      template: "welcome",
    }),
  );
  assert.equal(template.status, 400);

  const scheduled = await refused(
    client(afluem.sendingKey).messages.create(domain, {
      from,
      to: "ana@example.org",
      subject: "Later",
      text: "x",
      "o:deliverytime": "Fri, 14 Oct 2026 23:10:10 -0000",
    }),
  );
  assert.equal(scheduled.status, 501);
  assert.match(scheduled.details, /\/docs\/guides\/compatibility\//);

  const unsupported = await refused(client(afluem.adminKey).domains.list());
  assert.equal(unsupported.status, 501);
});

test("the key's hourly limit answers 429", async () => {
  const limited = client(afluem.limitedKey);
  const email = { from, to: "ana@example.org", subject: "One", text: "x" };
  assert.equal((await limited.messages.create(domain, email)).status, 200);
  const over = await refused(limited.messages.create(domain, email));
  assert.equal(over.status, 429);
});

test("unsubscribes are created, read, listed and removed as suppression records", async () => {
  const admin = client(afluem.adminKey);
  const created = await admin.suppressions.create(domain, "unsubscribes", {
    address: "tiago.ferraz@example.org",
    tag: "*",
  });
  assert.equal(created.status, 200);

  const got = await admin.suppressions.get(domain, "unsubscribes", "tiago.ferraz@example.org");
  assert.ok("tags" in got);
  assert.equal(got.address, "tiago.ferraz@example.org");
  assert.deepEqual(got.tags, ["*"]);

  const list = await admin.suppressions.list(domain, "unsubscribes", { limit: 10 });
  assert.ok(list.items.some((u) => "address" in u && u.address === "tiago.ferraz@example.org"));

  const removed = await admin.suppressions.destroy(
    domain,
    "unsubscribes",
    "tiago.ferraz@example.org",
  );
  assert.equal(removed.message, "Unsubscribe event has been removed");

  const bounce = await refused(admin.suppressions.get(domain, "bounces", "ana@example.org"));
  assert.equal(bounce.status, 404);
});

test("a webhook verifies with Mailgun's documented verification code", () => {
  const { signature, "event-data": event } = JSON.parse(afluem.webhook.body) as {
    signature: { timestamp: string; token: string; signature: string };
    "event-data": { event: string; recipient: string; "delivery-status": { code: number } };
  };
  const verify = ({
    signingKey,
    timestamp,
    token,
    signature,
  }: {
    signingKey: string;
    timestamp: string;
    token: string;
    signature: string;
  }) => {
    const encodedToken = createHmac("sha256", signingKey)
      .update(timestamp.concat(token))
      .digest("hex");
    return encodedToken === signature;
  };
  assert.ok(verify({ signingKey: afluem.webhook.secret, ...signature }));
  assert.ok(!verify({ signingKey: "another-key", ...signature }));
  assert.ok(
    !verify({ signingKey: afluem.webhook.secret, ...signature, token: `${signature.token}0` }),
  );
  assert.equal(event.event, "delivered");
  assert.equal(event.recipient, "ana@example.org");
  assert.equal(event["delivery-status"].code, 250);
});
