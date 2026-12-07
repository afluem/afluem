import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { dirname, join } from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";
import { parseAllDocuments } from "yaml";

const chart = join(dirname(fileURLToPath(import.meta.url)), "..");
const image = process.env.AFLUEM_IMAGE;

const values = {
  "database.existingSecret": "afluem-db",
  "secretKey.existingSecret": "afluem-secret-key",
  hostname: "mail.example.com",
  "track.enabled": "true",
  "delivery.enabled": "true",
  "delivery.nodes[0].name": "mta-1",
};

function workloads() {
  const out = execFileSync(
    "helm",
    [
      "template",
      "afluem",
      chart,
      ...Object.entries(values).flatMap(([k, v]) => ["--set", `${k}=${v}`]),
    ],
    { encoding: "utf8" },
  );
  return parseAllDocuments(out)
    .map((d) => d.toJSON())
    .filter((d) => d && (d.kind === "Deployment" || d.kind === "Job"));
}

function dockerFlags(pod, container) {
  const sc = container.securityContext ?? {};
  const flags = [];
  for (const cap of sc.capabilities?.drop ?? []) flags.push(`--cap-drop=${cap}`);
  for (const cap of sc.capabilities?.add ?? []) flags.push(`--cap-add=${cap}`);
  if (sc.allowPrivilegeEscalation === false) flags.push("--security-opt=no-new-privileges");
  if (sc.readOnlyRootFilesystem) flags.push("--read-only");
  const user = sc.runAsUser ?? pod.securityContext?.runAsUser;
  const group = sc.runAsGroup ?? pod.securityContext?.runAsGroup;
  if (user !== undefined) flags.push(`--user=${user}${group !== undefined ? `:${group}` : ""}`);
  return flags;
}

test("start the image under the securityContext of every rendered workload", {
  skip: image ? false : "set AFLUEM_IMAGE, as just image-check does",
}, () => {
  const seen = new Set();
  for (const w of workloads()) {
    const pod = w.spec.template.spec;
    for (const c of pod.containers) {
      const flags = dockerFlags(pod, c);
      const key = flags.join(" ");
      if (seen.has(key)) continue;
      seen.add(key);
      try {
        execFileSync("docker", ["run", "--rm", ...flags, image, "version"], {
          encoding: "utf8",
          stdio: ["ignore", "pipe", "pipe"],
        });
      } catch (err) {
        assert.fail(
          `${w.kind} ${w.metadata.name}: docker run ${key} ${image} version failed: ${err.stderr}`,
        );
      }
    }
  }
  assert.ok(seen.size > 0, "no workload rendered");
});
