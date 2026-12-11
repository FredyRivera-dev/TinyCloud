import assert from "node:assert/strict";
import test from "node:test";
import worker, { parseInstallerPath, parseVersion, upstreamUrl } from "./index.js";

test("parseInstallerPath accepts full and cli aliases only", () => {
  assert.equal(parseInstallerPath("/installer/full"), "full");
  assert.equal(parseInstallerPath("/installer/full.sh"), "full");
  assert.equal(parseInstallerPath("/installer/cli"), "cli");
  assert.equal(parseInstallerPath("/installer/cli.sh"), "cli");
  assert.equal(parseInstallerPath("/installer/other"), null);
  assert.equal(parseInstallerPath("/install/full"), null);
  assert.equal(parseInstallerPath("/installer/full/extra"), null);
});

test("parseVersion resolves latest, branches and pinned releases", () => {
  assert.deepEqual(parseVersion(null), { type: "latest", cacheKey: "latest" });
  assert.deepEqual(parseVersion("latest"), { type: "latest", cacheKey: "latest" });
  assert.deepEqual(parseVersion("main"), {
    type: "branch",
    branch: "main",
    cacheKey: "main",
  });
  assert.deepEqual(parseVersion("v1.2.3"), {
    type: "release",
    version: "1.2.3",
    tag: "v1.2.3",
    cacheKey: "1.2.3",
  });
  assert.equal(parseVersion("../main"), null);
  assert.equal(parseVersion("1.2"), null);
  assert.equal(parseVersion("latest/extra"), null);
});

test("upstreamUrl maps kinds and version forms to GitHub files", () => {
  const repo = "FredyRivera-dev/tinycloud";
  assert.equal(
    upstreamUrl(repo, "full", parseVersion("main")!),
    "https://raw.githubusercontent.com/FredyRivera-dev/tinycloud/main/install/full.sh",
  );
  assert.equal(
    upstreamUrl(repo, "cli", parseVersion(null)!),
    "https://github.com/FredyRivera-dev/tinycloud/releases/latest/download/install-cli.sh",
  );
  assert.equal(
    upstreamUrl(repo, "full", parseVersion("v1.2.3")!),
    "https://github.com/FredyRivera-dev/tinycloud/releases/download/v1.2.3/install-full.sh",
  );
});

test("health endpoint does not touch GitHub or the cache", async () => {
  const response = await worker.fetch(
    new Request("https://installer.example.test/healthz"),
    {},
    { waitUntil: () => undefined } as ExecutionContext,
  );
  assert.equal(response.status, 200);
  assert.equal(await response.text(), "ok\n");
});

test("root help uses the request origin instead of a placeholder", async () => {
  const response = await worker.fetch(
    new Request("https://installer.example.test/"),
    {},
    { waitUntil: () => undefined } as ExecutionContext,
  );
  assert.equal(response.status, 200);
  const body = await response.text();
  assert.ok(body.includes("https://installer.example.test/installer/full"));
  assert.ok(!body.includes("YOUR-DOMAIN"));
});

test("invalid versions are rejected before any upstream fetch", async () => {
  const response = await worker.fetch(
    new Request("https://installer.example.test/installer/full?v=%2e%2e%2fmain"),
    {},
    { waitUntil: () => undefined } as ExecutionContext,
  );
  assert.equal(response.status, 400);
});
