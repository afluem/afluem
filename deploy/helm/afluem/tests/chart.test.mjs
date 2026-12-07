import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { dirname, join } from "node:path";
import { describe, test } from "node:test";
import { fileURLToPath } from "node:url";
import { parseAllDocuments } from "yaml";

const chart = join(dirname(fileURLToPath(import.meta.url)), "..");
const digest = `sha256:${"a".repeat(64)}`;

const base = { "database.existingSecret": "afluem-db" };
const secret = { "secretKey.existingSecret": "afluem-secret-key" };
const delivery = {
  ...base,
  ...secret,
  hostname: "mail.example.com",
  "delivery.enabled": "true",
  "delivery.nodes[0].name": "mta-1",
  "delivery.nodes[0].networkInterface": "eni-0123456789abcdef0",
  "delivery.nodes[1].name": "mta-2",
};

function args(values) {
  return Object.entries(values).flatMap(([k, v]) => ["--set", `${k}=${v}`]);
}

function render(values) {
  const out = execFileSync("helm", ["template", "afluem", chart, ...args(values)], {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
  });
  return parseAllDocuments(out)
    .map((d) => d.toJSON())
    .filter(Boolean);
}

function renderError(values) {
  try {
    render(values);
  } catch (err) {
    return String(err.stderr);
  }
  assert.fail("helm template succeeded; expected a render failure");
}

function find(docs, kind, name) {
  const doc = docs.find((d) => d.kind === kind && d.metadata.name === name);
  assert.ok(
    doc,
    `${kind} ${name} not rendered; got ${docs.map((d) => `${d.kind}/${d.metadata.name}`).join(", ")}`,
  );
  return doc;
}

function env(workload) {
  const vars = workload.spec.template.spec.containers[0].env;
  return Object.fromEntries(vars.map((v) => [v.name, v.value ?? v.valueFrom]));
}

function selected(service, workloads) {
  return workloads.filter((w) =>
    Object.entries(service.spec.selector).every(
      ([k, v]) => w.spec.template.metadata.labels[k] === v,
    ),
  );
}

describe("defaults", () => {
  const docs = render(base);

  test("run edge and jobs as their own Deployments, without delivery or track", () => {
    const deployments = docs.filter((d) => d.kind === "Deployment").map((d) => d.metadata.name);
    assert.deepEqual(deployments.sort(), ["afluem-edge", "afluem-jobs"]);
    assert.equal(env(find(docs, "Deployment", "afluem-edge")).AFLUEM_MODES, "edge");
    assert.equal(env(find(docs, "Deployment", "afluem-jobs")).AFLUEM_MODES, "jobs");
  });

  test("migrate in a pre-install and pre-upgrade Job, so pods do not migrate at boot", () => {
    const job = find(docs, "Job", "afluem-migrate");
    assert.equal(job.metadata.annotations["helm.sh/hook"], "pre-install,pre-upgrade");
    assert.deepEqual(job.spec.template.spec.containers[0].args, ["migrate"]);
    assert.equal(job.spec.template.spec.automountServiceAccountToken, false);
    assert.equal(env(find(docs, "Deployment", "afluem-edge")).AFLUEM_MIGRATE, "false");
  });

  test("give every selector a component, so a Service reaches only its role", () => {
    const workloads = docs.filter((d) => d.kind === "Deployment");
    for (const w of workloads) {
      assert.ok(
        w.spec.selector.matchLabels["app.kubernetes.io/component"],
        `${w.metadata.name} selector`,
      );
    }
    const edge = find(docs, "Service", "afluem-edge");
    assert.deepEqual(
      selected(edge, workloads).map((w) => w.metadata.name),
      ["afluem-edge"],
    );
  });

  test("mount no Kubernetes API token and run as nonroot without privilege escalation", () => {
    assert.equal(find(docs, "ServiceAccount", "afluem").automountServiceAccountToken, false);
    for (const w of docs.filter((d) => d.kind === "Deployment")) {
      const pod = w.spec.template.spec;
      assert.equal(pod.automountServiceAccountToken, false);
      assert.equal(pod.securityContext.runAsNonRoot, true);
      assert.equal(pod.containers[0].securityContext.allowPrivilegeEscalation, false);
      assert.equal(pod.containers[0].securityContext.readOnlyRootFilesystem, true);
    }
  });

  test("keep NET_BIND_SERVICE in every container, which the image's file capability needs to start", () => {
    for (const w of docs.filter((d) => d.kind === "Deployment" || d.kind === "Job")) {
      assert.deepEqual(
        w.spec.template.spec.containers[0].securityContext.capabilities,
        { drop: ["ALL"], add: ["NET_BIND_SERVICE"] },
        w.metadata.name,
      );
    }
  });

  test("probe /healthz for liveness and /readyz for readiness on the admin port", () => {
    const c = find(docs, "Deployment", "afluem-edge").spec.template.spec.containers[0];
    assert.equal(c.livenessProbe.httpGet.path, "/healthz");
    assert.equal(c.readinessProbe.httpGet.path, "/readyz");
    assert.equal(c.readinessProbe.httpGet.port, "admin");
  });

  test("spread pods over zones and hosts, and keep one pod per role through a drain", () => {
    const spread = find(docs, "Deployment", "afluem-edge").spec.template.spec
      .topologySpreadConstraints;
    assert.deepEqual(
      spread.map((s) => s.topologyKey),
      ["topology.kubernetes.io/zone", "kubernetes.io/hostname"],
    );
    assert.equal(find(docs, "PodDisruptionBudget", "afluem-edge").spec.maxUnavailable, 1);
    assert.equal(find(docs, "PodDisruptionBudget", "afluem-jobs").spec.maxUnavailable, 1);
  });

  test("run SMTP submission on an unprivileged container port", () => {
    assert.equal(env(find(docs, "Deployment", "afluem-edge")).AFLUEM_SUBMISSION_ADDR, ":2587");
  });

  test("leave out the secret key, ServiceMonitor, NetworkPolicy, Ingress and HPA", () => {
    assert.equal(env(find(docs, "Deployment", "afluem-edge")).AFLUEM_SECRET_KEY, undefined);
    for (const kind of ["ServiceMonitor", "NetworkPolicy", "Ingress", "HorizontalPodAutoscaler"]) {
      assert.equal(docs.filter((d) => d.kind === kind).length, 0, kind);
    }
  });
});

describe("delivery", () => {
  const docs = render(delivery);

  test("render one Deployment per node, on the host network, replaced with Recreate", () => {
    for (const name of ["mta-1", "mta-2"]) {
      const d = find(docs, "Deployment", `afluem-delivery-${name}`);
      assert.equal(d.spec.replicas, 1);
      assert.equal(d.spec.strategy.type, "Recreate");
      assert.equal(d.spec.template.spec.hostNetwork, true);
      assert.equal(d.spec.template.spec.dnsPolicy, "ClusterFirstWithHostNet");
      assert.deepEqual(d.spec.template.spec.nodeSelector, { "afluem.com/delivery-node": name });
      assert.equal(env(d).AFLUEM_NODE_ID, name);
      assert.equal(env(d).AFLUEM_MODES, "delivery");
      assert.equal(env(d).AFLUEM_HOSTNAME, "mail.example.com");
      assert.deepEqual(env(d).AFLUEM_SECRET_KEY, {
        secretKeyRef: { name: "afluem-secret-key", key: "key" },
      });
    }
  });

  test("pass the dedicated network interface only to the node that names one", () => {
    assert.equal(
      env(find(docs, "Deployment", "afluem-delivery-mta-1")).AFLUEM_EC2_NETWORK_INTERFACE,
      "eni-0123456789abcdef0",
    );
    assert.equal(
      env(find(docs, "Deployment", "afluem-delivery-mta-2")).AFLUEM_EC2_NETWORK_INTERFACE,
      undefined,
    );
  });

  test("select each node's pod alone, never another role or node", () => {
    const workloads = docs.filter((d) => d.kind === "Deployment");
    for (const w of workloads) {
      const matching = workloads.filter((o) =>
        Object.entries(w.spec.selector.matchLabels).every(
          ([k, v]) => o.spec.template.metadata.labels[k] === v,
        ),
      );
      assert.deepEqual(
        matching.map((o) => o.metadata.name),
        [w.metadata.name],
      );
    }
  });

  test("bind 25, 80 and 443 with NET_BIND_SERVICE as the only capability", () => {
    const c = find(docs, "Deployment", "afluem-delivery-mta-1").spec.template.spec.containers[0];
    assert.deepEqual(c.securityContext.capabilities, { drop: ["ALL"], add: ["NET_BIND_SERVICE"] });
    assert.equal(c.securityContext.allowPrivilegeEscalation, false);
    assert.deepEqual(
      c.ports.map((p) => p.containerPort),
      [25, 80, 443, 9090],
    );
  });

  test("move the admin port when 9090 is taken on the host", () => {
    const d = find(
      render({ ...delivery, "delivery.adminPort": "9190" }),
      "Deployment",
      "afluem-delivery-mta-1",
    );
    assert.equal(env(d).AFLUEM_ADMIN_ADDR, ":9190");
  });

  test("fail without a hostname, a secret key or a node", () => {
    assert.match(
      renderError({ ...delivery, hostname: "" }),
      /hostname is required by the delivery role/,
    );
    assert.match(
      renderError({ ...delivery, "secretKey.existingSecret": "" }),
      /secretKey.existingSecret is required by the delivery role/,
    );
    assert.match(
      renderError({ ...base, ...secret, hostname: "mail.example.com", "delivery.enabled": "true" }),
      /delivery.nodes lists no node/,
    );
  });

  test("fail on a node name Kubernetes or AFLUEM_NODE_ID rejects, a repeated name or a bad interface ID", () => {
    assert.match(
      renderError({ ...delivery, "delivery.nodes[0].name": "MTA_1" }),
      /must be 1 to 40 lowercase letters/,
    );
    assert.match(
      renderError({ ...delivery, "delivery.nodes[1].name": "mta-1" }),
      /lists "mta-1" twice/,
    );
    assert.match(
      renderError({ ...delivery, "delivery.nodes[0].networkInterface": "eth1" }),
      /is not a network interface ID/,
    );
  });
});

describe("secrets and names", () => {
  test("fail without the database Secret, and say how to create it", () => {
    assert.match(renderError({}), /database.existingSecret is required: create a Secret/);
  });

  test("fail when track runs without the secret key", () => {
    assert.match(
      renderError({ ...base, "track.enabled": "true" }),
      /secretKey.existingSecret is required by the track role/,
    );
  });

  test("fail when the edge gets a submission name without the secret key", () => {
    assert.match(
      renderError({ ...base, submissionHostname: "smtp.example.com" }),
      /secretKey.existingSecret is required by the edge role/,
    );
  });

  test("fail on a submission Service without a submission name", () => {
    assert.match(
      renderError({ ...base, "edge.submission.service.enabled": "true" }),
      /needs a submission name/,
    );
  });

  test("fail when every role is off", () => {
    assert.match(
      renderError({ ...base, "edge.enabled": "false", "jobs.enabled": "false" }),
      /no role is enabled/,
    );
  });

  test("fail on an unknown migrations mode", () => {
    assert.match(
      renderError({ ...base, "migrations.mode": "later" }),
      /migrations.mode must be boot or job/,
    );
  });

  test("migrate at boot and render no Job in boot mode", () => {
    const docs = render({ ...base, "migrations.mode": "boot" });
    assert.equal(docs.filter((d) => d.kind === "Job").length, 0);
    assert.equal(env(find(docs, "Deployment", "afluem-edge")).AFLUEM_MIGRATE, "true");
  });
});

describe("options", () => {
  test("pin the image by digest and keep the tag readable", () => {
    const docs = render({ ...base, "image.tag": "v0.1.0", "image.digest": digest });
    for (const w of docs.filter((d) => d.kind === "Deployment" || d.kind === "Job")) {
      assert.equal(
        w.spec.template.spec.containers[0].image,
        `ghcr.io/afluem/afluem:v0.1.0@${digest}`,
      );
    }
    assert.match(
      renderError({ ...base, "image.digest": "latest" }),
      /image.digest must be sha256:/,
    );
  });

  test("give every pod the image pull secrets and pod annotations", () => {
    const docs = render({
      ...base,
      "imagePullSecrets[0].name": "ghcr",
      "podAnnotations.example\\.com/team": "mail",
      "edge.podAnnotations.example\\.com/role": "edge",
    });
    const edge = find(docs, "Deployment", "afluem-edge").spec.template;
    assert.deepEqual(edge.spec.imagePullSecrets, [{ name: "ghcr" }]);
    assert.deepEqual(edge.metadata.annotations, {
      "example.com/team": "mail",
      "example.com/role": "edge",
    });
    assert.deepEqual(find(docs, "Job", "afluem-migrate").spec.template.spec.imagePullSecrets, [
      { name: "ghcr" },
    ]);
  });

  test("scale edge and track with an HPA, which then owns the replica count", () => {
    const docs = render({
      ...base,
      ...secret,
      "track.enabled": "true",
      "edge.autoscaling.enabled": "true",
      "track.autoscaling.enabled": "true",
    });
    assert.equal(find(docs, "Deployment", "afluem-edge").spec.replicas, undefined);
    assert.equal(
      find(docs, "HorizontalPodAutoscaler", "afluem-edge").spec.scaleTargetRef.name,
      "afluem-edge",
    );
    assert.equal(
      find(docs, "HorizontalPodAutoscaler", "afluem-track").spec.scaleTargetRef.name,
      "afluem-track",
    );
  });

  test("serve the console through an Ingress to the edge Service", () => {
    const docs = render({
      ...base,
      "edge.ingress.enabled": "true",
      "edge.ingress.hosts[0]": "console.example.com",
    });
    const rule = find(docs, "Ingress", "afluem-edge").spec.rules[0];
    assert.equal(rule.host, "console.example.com");
    assert.equal(rule.http.paths[0].backend.service.name, "afluem-edge");
    assert.match(
      renderError({ ...base, "edge.ingress.enabled": "true" }),
      /edge.ingress.hosts lists no host/,
    );
  });

  test("expose SMTP submission on 587 through its own Service", () => {
    const docs = render({
      ...base,
      ...secret,
      submissionHostname: "smtp.example.com",
      "edge.submission.service.enabled": "true",
    });
    const svc = find(docs, "Service", "afluem-submission");
    assert.equal(svc.spec.type, "LoadBalancer");
    assert.deepEqual(svc.spec.ports, [{ name: "submission", port: 587, targetPort: "submission" }]);
    assert.equal(
      env(find(docs, "Deployment", "afluem-edge")).AFLUEM_SUBMISSION_HOSTNAME,
      "smtp.example.com",
    );
    assert.equal(
      env(find(docs, "Deployment", "afluem-jobs")).AFLUEM_SUBMISSION_HOSTNAME,
      "smtp.example.com",
    );
  });

  test("serve tracking on 80 and 443 of its Service", () => {
    const docs = render({ ...base, ...secret, "track.enabled": "true" });
    const svc = find(docs, "Service", "afluem-track");
    assert.deepEqual(
      svc.spec.ports.map((p) => [p.port, p.targetPort]),
      [
        [80, "http"],
        [443, "https"],
      ],
    );
    assert.equal(env(find(docs, "Deployment", "afluem-track")).AFLUEM_MODES, "track");
    assert.equal(env(find(docs, "Deployment", "afluem-track")).AFLUEM_TRACK_TLS_ADDR, ":8443");
    assert.equal(env(find(docs, "Deployment", "afluem-jobs")).AFLUEM_TRACK_TLS_ADDR, ":8443");
    assert.equal(
      env(find(render({ ...base, ...secret }), "Deployment", "afluem-jobs")).AFLUEM_TRACK_TLS_ADDR,
      undefined,
    );
  });

  test("scrape /metrics of every running role through one ServiceMonitor", () => {
    const docs = render({ ...delivery, "metrics.serviceMonitor.enabled": "true" });
    const monitor = find(docs, "ServiceMonitor", "afluem");
    assert.equal(monitor.spec.endpoints[0].path, "/metrics");
    const metrics = docs.filter(
      (d) => d.kind === "Service" && d.metadata.labels["afluem.com/metrics"] === "true",
    );
    assert.deepEqual(metrics.map((s) => s.metadata.name).sort(), [
      "afluem-delivery-metrics",
      "afluem-edge-metrics",
      "afluem-jobs-metrics",
    ]);
  });

  test("admit only public ports, and the admin port only from metricsFrom", () => {
    const docs = render({
      ...base,
      "networkPolicy.enabled": "true",
      "networkPolicy.metricsFrom[0].namespaceSelector.matchLabels.name": "monitoring",
    });
    const edge = find(docs, "NetworkPolicy", "afluem-edge").spec;
    assert.deepEqual(edge.ingress[0].ports, [{ port: "http" }, { port: "submission" }]);
    assert.deepEqual(edge.ingress[1].ports, [{ port: "admin" }]);
    const jobs = find(
      render({ ...base, "networkPolicy.enabled": "true" }),
      "NetworkPolicy",
      "afluem-jobs",
    ).spec;
    assert.deepEqual(jobs.ingress, []);
  });

  test("pass trustedProxies to edge and track only, and nothing when empty", () => {
    const docs = render({
      ...base,
      ...secret,
      "track.enabled": "true",
      trustedProxies: "{10.0.0.0/16,192.0.2.7}",
    });
    for (const name of ["afluem-edge", "afluem-track"]) {
      assert.equal(
        env(find(docs, "Deployment", name)).AFLUEM_TRUSTED_PROXIES,
        "10.0.0.0/16,192.0.2.7",
      );
    }
    assert.equal(env(find(docs, "Deployment", "afluem-jobs")).AFLUEM_TRUSTED_PROXIES, undefined);
    assert.equal(
      env(find(render(base), "Deployment", "afluem-edge")).AFLUEM_TRUSTED_PROXIES,
      undefined,
    );
  });

  test("annotate the ServiceAccount, such as for IAM roles for service accounts", () => {
    const docs = render({
      ...base,
      "serviceAccount.annotations.eks\\.amazonaws\\.com/role-arn":
        "arn:aws:iam::111122223333:role/afluem",
    });
    assert.equal(
      find(docs, "ServiceAccount", "afluem").metadata.annotations["eks.amazonaws.com/role-arn"],
      "arn:aws:iam::111122223333:role/afluem",
    );
  });
});
