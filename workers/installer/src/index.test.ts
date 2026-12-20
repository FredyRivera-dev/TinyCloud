import assert from "node:assert/strict";
import test from "node:test";
import worker, {
  installerHelp,
  latestReleaseVersion,
  parseInstallerPath,
  parseLatestReleaseLocation,
  parseVersion,
  upstreamUrl,
} from "./index.js";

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

test("parseLatestReleaseLocation extracts version tags from GitHub redirects", () => {
  assert.equal(
    parseLatestReleaseLocation(
      "https://github.com/FredyRivera-dev/TinyCloud/releases/tag/v1.2.3",
    ),
    "1.2.3",
  );
  assert.equal(
    parseLatestReleaseLocation(
      "https://github.com/FredyRivera-dev/TinyCloud/releases/tag/v1.2.3/",
    ),
    "1.2.3",
  );
  assert.equal(
    parseLatestReleaseLocation(
      "https://github.com/FredyRivera-dev/TinyCloud/releases/tag/1.2.3",
    ),
    "1.2.3",
  );
  assert.equal(
    parseLatestReleaseLocation(
      "https://github.com/FredyRivera-dev/TinyCloud/releases/tag/v1.2.3-rc.1",
    ),
    "1.2.3-rc.1",
  );
  assert.equal(
    parseLatestReleaseLocation(
      "https://github.com/FredyRivera-dev/TinyCloud/releases/latest",
    ),
    null,
  );
  assert.equal(
    parseLatestReleaseLocation(
      "https://github.com/FredyRivera-dev/TinyCloud/releases/tag/not-a-version",
    ),
    null,
  );
  assert.equal(parseLatestReleaseLocation(null), null);
});

test("latestReleaseVersion reads GitHub's latest release redirect", async () => {
  const fetcher = (async () =>
    new Response(null, {
      status: 302,
      headers: {
        Location:
          "https://github.com/FredyRivera-dev/TinyCloud/releases/tag/v1.2.3",
      },
    })) as typeof fetch;
  assert.equal(
    await latestReleaseVersion("FredyRivera-dev/tinycloud", fetcher),
    "1.2.3",
  );

  const offline = (async () => {
    throw new Error("offline");
  }) as typeof fetch;
  assert.equal(
    await latestReleaseVersion("FredyRivera-dev/tinycloud", offline),
    null,
  );
});

test("installerHelp pins the latest version in the examples", () => {
  const body = installerHelp("https://installer.example.test", "1.2.3");
  assert.equal((body.match(/\?v=1\.2\.3/g) ?? []).length, 2);
  assert.ok(body.includes("pin an exact release with v=1.2.3."));
});

test("installerHelp falls back to latest when the release lookup fails", () => {
  const body = installerHelp("https://installer.example.test", null);
  assert.equal((body.match(/\?v=latest/g) ?? []).length, 2);
  assert.ok(body.includes("pin an exact release with v=X.Y.Z."));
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

test("root help uses the latest release and the request origin", async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (async () =>
    new Response(null, {
      status: 302,
      headers: {
        Location:
          "https://github.com/FredyRivera-dev/TinyCloud/releases/tag/v1.2.3",
      },
    })) as typeof fetch;
  try {
    const response = await worker.fetch(
      new Request("https://installer.example.test/"),
      {},
      { waitUntil: () => undefined } as ExecutionContext,
    );
    assert.equal(response.status, 200);
    const body = await response.text();
    assert.ok(body.includes("https://installer.example.test/installer/full"));
    assert.ok(body.includes("?v=1.2.3"));
    assert.ok(body.includes("pin an exact release with v=1.2.3."));
    assert.ok(!body.includes("YOUR-DOMAIN"));
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("release endpoint returns the latest version and update commands", async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (async () =>
    new Response(null, {
      status: 302,
      headers: {
        Location: "https://github.com/FredyRivera-dev/TinyCloud/releases/tag/v1.2.3",
      },
    })) as typeof fetch;
  try {
    const response = await worker.fetch(
      new Request("https://installer.example.test/releases/latest"),
      {},
      { waitUntil: () => undefined } as ExecutionContext,
    );
    assert.equal(response.status, 200);
    assert.equal(response.headers.get("Access-Control-Allow-Origin"), "*");
    assert.equal(response.headers.get("Cache-Control"), "public, max-age=60");
    const body = (await response.json()) as {
      version: string;
      tag: string;
      update: Record<string, string>;
      installers: Record<string, string>;
    };
    assert.equal(body.version, "1.2.3");
    assert.equal(body.tag, "v1.2.3");
    assert.equal(
      body.update.full,
      "curl -fsSL https://installer.example.test/installer/full | bash",
    );
    assert.equal(
      body.installers.cli,
      "https://installer.example.test/installer/cli",
    );
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("release endpoint degrades when GitHub is unreachable", async () => {
  const originalFetch = globalThis.fetch;
  globalThis.fetch = (async () => {
    throw new Error("offline");
  }) as typeof fetch;
  try {
    const response = await worker.fetch(
      new Request("https://installer.example.test/releases/latest"),
      {},
      { waitUntil: () => undefined } as ExecutionContext,
    );
    assert.equal(response.status, 503);
    const body = (await response.json()) as { error: string };
    assert.equal(body.error, "release_unavailable");
  } finally {
    globalThis.fetch = originalFetch;
  }
});

test("invalid versions are rejected before any upstream fetch", async () => {
  const response = await worker.fetch(
    new Request("https://installer.example.test/installer/full?v=%2e%2e%2fmain"),
    {},
    { waitUntil: () => undefined } as ExecutionContext,
  );
  assert.equal(response.status, 400);
});
