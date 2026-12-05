import { createHash } from "node:crypto";
import { readdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const [root] = process.argv.slice(2);
if (!root) {
  console.error("usage: node scripts/csp.mjs <dist>");
  process.exit(2);
}

const hash = (text) => `'sha256-${createHash("sha256").update(text, "utf8").digest("base64")}'`;

function inlineHashes(html, tag) {
  const hashes = new Set();
  for (const [, attrs, body] of html.matchAll(new RegExp(`<${tag}(\\b[^>]*)>([\\s\\S]*?)</${tag}>`, "g"))) {
    if (!/\bsrc=/.test(attrs) && body.length > 0) hashes.add(hash(body));
  }
  return [...hashes];
}

function policy(html) {
  return [
    "default-src 'self'",
    `script-src 'self' 'wasm-unsafe-eval' ${inlineHashes(html, "script").join(" ")}`.trim(),
    `style-src 'self' ${inlineHashes(html, "style").join(" ")}`.trim(),
    "style-src-attr 'unsafe-inline'",
    "img-src 'self' data:",
    "connect-src 'self'",
    "object-src 'none'",
    "base-uri 'none'",
    "form-action 'self'",
  ].join("; ");
}

let pages = 0;
for (const entry of readdirSync(root, { recursive: true })) {
  const file = join(root, String(entry));
  if (!file.endsWith(".html")) continue;
  const html = readFileSync(file, "utf8");
  if (!html.includes("<head>")) throw new Error(`${file}: no <head>`);
  const meta = `<meta http-equiv="content-security-policy" content="${policy(html)}">`;
  writeFileSync(file, html.replace("<head>", `<head>${meta}`));
  pages += 1;
}
console.log(`csp: ${pages} pages`);
