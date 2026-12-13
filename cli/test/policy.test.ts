import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import test from "node:test";
import { analyzeProject } from "../src/analyze.js";
import { findUnescapedHashes } from "../src/env.js";

interface TempContext {
  after: (fn: () => Promise<void>) => void;
}

function appConfig(name: string, extra: Record<string, unknown> = {}): unknown {
  return {
    version: 2,
    compose: "compose.yml",
    services: {
      [name]: { type: "app", ...extra },
    },
  };
}

async function writeProject(
  t: TempContext,
  compose: string,
  config: unknown = appConfig("web"),
): Promise<string> {
  const root = await mkdtemp(path.join(tmpdir(), "tinycloud-policy-test-"));
  t.after(async () => {
    await rm(root, { recursive: true, force: true });
  });
  await writeFile(path.join(root, "tinycloud.json"), JSON.stringify(config, null, 2) + "\n");
  await writeFile(path.join(root, "compose.yml"), compose);
  return root;
}

function caddyCompose(hash: string): string {
  return `
services:
  caddy:
    image: caddy:2
    configs:
      - source: caddyfile
        target: /etc/caddy/Caddyfile
configs:
  caddyfile:
    content: |
      :8081 {
        basic_auth {
          fredy ${hash}
        }
        reverse_proxy metube:8081
      }
`;
}

test("driver_opts with a host device is an error and includes the path", async (t) => {
  const root = await writeProject(
    t,
    `
services:
  web:
    image: nginx
    volumes:
      - downloads:/downloads
volumes:
  downloads:
    name: metube-downloads
    driver: local
    driver_opts:
      type: none
      o: bind
      device: /home/fredy/metube-data/downloads
`,
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.valid, false);
  const diagnostic = analysis.errors.find(
    (entry) => entry.code === "compose.volume_driver_opts",
  );
  assert.ok(diagnostic);
  assert.match(diagnostic.message, /\/home\/fredy\/metube-data\/downloads/);
  assert.match(diagnostic.message, /host path volume in disguise/);
});

test("driver_opts is rejected even when it is not a map", async (t) => {
  const root = await writeProject(
    t,
    `
services:
  web:
    image: nginx
    volumes:
      - downloads:/downloads
volumes:
  downloads:
    driver_opts: type=none
`,
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.valid, false);
  assert.ok(analysis.errors.some((entry) => entry.code === "compose.volume_driver_opts"));
});

test("a direct bind mount is an error", async (t) => {
  const root = await writeProject(
    t,
    `
services:
  web:
    image: nginx
    volumes:
      - /home/fredy/metube-data/downloads:/downloads
`,
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.valid, false);
  assert.ok(analysis.errors.some((entry) => entry.code === "service.bind_mount"));
});

test("an external volume is an error", async (t) => {
  const root = await writeProject(
    t,
    `
services:
  web:
    image: nginx
    volumes:
      - downloads:/downloads
volumes:
  downloads:
    external: true
`,
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.valid, false);
  assert.ok(analysis.errors.some((entry) => entry.code === "compose.volume_external"));
});

test("a local named volume without driver_opts is valid", async (t) => {
  const root = await writeProject(
    t,
    `
services:
  web:
    image: nginx
    volumes:
      - downloads:/downloads
volumes:
  downloads:
`,
    appConfig("web", { volumes: { downloads: { size: "1GiB" } } }),
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.valid, true, JSON.stringify(analysis.errors, null, 2));
});

test("inline config content does not require a host file", async (t) => {
  const root = await writeProject(
    t,
    `
services:
  caddy:
    image: caddy:2
    configs:
      - source: caddyfile
        target: /etc/caddy/Caddyfile
configs:
  caddyfile:
    content: |
      :8081 {
        respond "ok"
      }
`,
    appConfig("caddy"),
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.diagnostics.some((entry) => entry.code === "compose.configs"), false);
});

test("file-backed configs still warn about host files", async (t) => {
  const root = await writeProject(
    t,
    `
services:
  caddy:
    image: caddy:2
    configs:
      - source: caddyfile
        target: /etc/caddy/Caddyfile
configs:
  caddyfile:
    file: ./Caddyfile
`,
    appConfig("caddy"),
  );
  await writeFile(path.join(root, "Caddyfile"), ":8081 {\n  respond \"ok\"\n}\n");
  const analysis = await analyzeProject(root);
  assert.ok(analysis.warnings.some((entry) => entry.code === "compose.configs"));
});

test("an unescaped password hash is an error and not an env requirement", async (t) => {
  const root = await writeProject(
    t,
    caddyCompose("$2a$14$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB."),
    appConfig("caddy"),
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.valid, false);
  assert.ok(analysis.errors.some((entry) => entry.code === "environment.unescaped_hash"));
  assert.equal(
    analysis.environment.requirements.some((entry) => entry.name === "ymrsepMUp"),
    false,
  );
});

test("a partially escaped password hash is still an error", async (t) => {
  const root = await writeProject(
    t,
    caddyCompose("$$2a$14$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB."),
    appConfig("caddy"),
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.valid, false);
  assert.ok(analysis.errors.some((entry) => entry.code === "environment.unescaped_hash"));
});

test("an unescaped argon2 hash is an error", async (t) => {
  const root = await writeProject(
    t,
    caddyCompose(
      "$argon2id$v=19$m=65536,t=3,p=4$c29tZXNhbHQ$RdescudvJCsgt3ub+b+dWRWJTmaaJObG",
    ),
    appConfig("caddy"),
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.valid, false);
  assert.ok(analysis.errors.some((entry) => entry.code === "environment.unescaped_hash"));
});

test("an escaped password hash is accepted", async (t) => {
  const root = await writeProject(
    t,
    caddyCompose("$$2a$$14$$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB."),
    appConfig("caddy"),
  );
  const analysis = await analyzeProject(root);
  assert.equal(analysis.valid, true, JSON.stringify(analysis.errors, null, 2));
  assert.equal(analysis.environment.requirements.length, 0);
});

test("resolved compose does not turn an escaped hash into an env requirement", async (t) => {
  const root = await writeProject(
    t,
    caddyCompose("$$2a$$14$$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB."),
    appConfig("caddy"),
  );
  const analysis = await analyzeProject(root, { resolve: true });
  assert.equal(
    analysis.environment.requirements.some((entry) => entry.name === "ymrsepMUp"),
    false,
  );
  assert.equal(analysis.errors.some((entry) => entry.code === "environment.unescaped_hash"), false);
});

test("normal environment references keep working next to hashes", async (t) => {
  const root = await writeProject(
    t,
    `
services:
  web:
    image: nginx
    environment:
      FOO: \${FOO}
      HASH: $$2a$$14$$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB.
`,
  );
  const analysis = await analyzeProject(root);
  assert.ok(analysis.environment.requirements.some((entry) => entry.name === "FOO"));
});

test("findUnescapedHashes reports the compose location", () => {
  assert.deepEqual(
    findUnescapedHashes({
      configs: {
        caddyfile: {
          content: "$2a$14$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB.",
        },
      },
    }),
    ["configs.caddyfile.content"],
  );
  assert.deepEqual(
    findUnescapedHashes({
      configs: {
        caddyfile: {
          content: "$$2a$$14$$ymrsepMUp.aU/dr3gIuFWei/XGbHEGNSYa4Yq01IPAlPgWD.bvNB.",
        },
      },
    }),
    [],
  );
});
