import { readFileSync } from "node:fs";
import { parse, stringify } from "yaml";

const METHODS = ["get", "put", "post", "delete", "options", "head", "patch", "trace"];

const [source] = process.argv.slice(2);
if (!source) {
  console.error("usage: node scripts/public-openapi.mjs <openapi.yaml>");
  process.exit(2);
}
const spec = parse(readFileSync(source, "utf8"));
for (const [path, item] of Object.entries(spec.paths ?? {})) {
  for (const method of METHODS) {
    if (item[method]?.["x-stability-level"] === "alpha") delete item[method];
  }
  if (!METHODS.some((method) => item[method])) delete spec.paths[path];
}
const escape = (text) =>
  text
    .split("`")
    .map((part, i) => (i % 2 === 0 ? part.replaceAll("<", "&lt;").replaceAll(">", "&gt;") : part))
    .join("`");

function escapeDescriptions(node) {
  if (Array.isArray(node)) {
    node.forEach(escapeDescriptions);
  } else if (node && typeof node === "object") {
    for (const [key, value] of Object.entries(node)) {
      if ((key === "description" || key === "summary") && typeof value === "string") node[key] = escape(value);
      else escapeDescriptions(value);
    }
  }
}
escapeDescriptions(spec);

process.stdout.write(stringify(spec, { lineWidth: 0 }));
