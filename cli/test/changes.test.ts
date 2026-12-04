import assert from "node:assert/strict";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import test from "node:test";
import {
  analyzeProject,
  type PlanService,
  type ProjectAnalysis,
} from "../src/analyze.js";
import {
  compareProject,
  loadBaseline,
  type BaselineSnapshot,
} from "../src/changes.js";
import { checkEnvironmentFile } from "../src/env.js";
import {
  TinyCloudConfigSchema,
  type TinyCloudConfig,
} from "../src/schema.js";
import { runCommand } from "../src/system.js";

function config(raw: unknown): TinyCloudConfig {
  return TinyCloudConfigSchema.parse(raw);
}

function servicePlan(
  name: string,
  overrides: Partial<PlanService> = {},
): PlanService {
  return {
    name,
    managed: true,
    type: "app",
    engine: undefined,
    image: undefined,
    build: undefined,
    expose: [],
    ports: [],
    publishedPorts: [],
    randomHostPorts: [],
    publishesHostPorts: false,
    resources: undefined,
    volumes: [],
    namedVolumes: [],
    bindMounts: [],
    anonymousVolumes: [],
    envFiles: [],
    profiles: [],
    restart: "unless-stopped",
    oneShot: false,
    extendsFrom: undefined,
    ...overrides,
  };
}

function project(raw: unknown, plan: PlanService[] = []): ProjectAnalysis {
  return {
    root: "/repo",
    configPath: "/repo/tinycloud.json",
    composePath: "compose.yaml",
    config: config(raw),
    plan,
    environment: { requirements: [], files: [] },
    diagnostics: [],
    errors: [],
    warnings: [],
    info: [],
    valid: true,
  };
}

function baseline(raw: unknown, plan?: PlanService[]): BaselineSnapshot {
  return {
    path: "/baseline/tinycloud.json",
    kind: "config",
    config: config(raw),
    plan,
    planComplete: true,
    composeSpecified: true,
    notes: [],
  };
}

const BASE_CONFIG = {
  version: 2,
  compose: "compose.yaml",
  services: {
    web: {
      type: "app",
      expose: [{ domain: "old.example.com", port: 3000 }],
      resources: { cpu: 0.5, memory: "512MiB" },
      volumes: { uploads: { size: "2GiB" } },
    },
    db: {
      type: "database",
      engine: "postgres",
      resources: { cpu: 1, memory: "1GiB" },
      volumes: { pgdata: { size: "10GiB", backup: true } },
    },
  },
} as const;

test("identical policy produces no changes", () => {
  const plan = compareProject(project(BASE_CONFIG), baseline(BASE_CONFIG));
  assert.deepEqual(plan.changes, []);
  assert.equal(plan.blocked, false);
  assert.equal(plan.requiresConfirmation, false);
});

test("domain removal is confirmation and addition is safe", () => {
  const current = structuredClone(BASE_CONFIG) as unknown as {
    services: { web: { expose: { domain: string; port: number }[] } };
  };
  current.services.web.expose = [{ domain: "new.example.com", port: 3000 }];

  const plan = compareProject(project(current), baseline(BASE_CONFIG));
  assert.deepEqual(
    plan.changes.map((change) => [change.code, change.severity]),
    [
      ["expose.removed", "confirm"],
      ["expose.added", "safe"],
    ],
  );
  assert.equal(plan.requiresConfirmation, true);
  assert.equal(plan.blocked, false);
});

test("changing the database engine is blocked", () => {
  const current = structuredClone(BASE_CONFIG) as unknown as {
    services: { db: { engine: string } };
  };
  current.services.db.engine = "mariadb";

  const plan = compareProject(project(current), baseline(BASE_CONFIG));
  assert.equal(plan.blocked, true);
  assert.equal(plan.changes[0]?.code, "service.engine_changed");
  assert.equal(plan.changes[0]?.severity, "blocked");
});

test("removing a volume policy is blocked and moving it is safe", () => {
  const removed = structuredClone(BASE_CONFIG) as unknown as {
    services: { web: { volumes?: Record<string, unknown> } };
  };
  delete removed.services.web.volumes;

  const removedPlan = compareProject(project(removed), baseline(BASE_CONFIG));
  assert.equal(removedPlan.blocked, true);
  assert.equal(
    removedPlan.changes.some((change) => change.code === "volume.removed"),
    true,
  );

  const moved = structuredClone(BASE_CONFIG) as unknown as {
    services: {
      web: { volumes?: Record<string, unknown> };
      db: { volumes: Record<string, unknown> };
    };
  };
  delete moved.services.web.volumes;
  moved.services.db.volumes.uploads = { size: "2GiB" };

  const movedPlan = compareProject(project(moved), baseline(BASE_CONFIG));
  assert.equal(movedPlan.blocked, false);
  assert.equal(
    movedPlan.changes.some((change) => change.code === "volume.moved"),
    true,
  );
});

test("resource increases are safe and decreases need confirmation", () => {
  const current = structuredClone(BASE_CONFIG) as unknown as {
    services: {
      web: { resources: { cpu: number; memory: string } };
    };
  };
  current.services.web.resources = { cpu: 1, memory: "256MiB" };

  const plan = compareProject(project(current), baseline(BASE_CONFIG));
  assert.equal(
    plan.changes.some(
      (change) => change.code === "resources.cpu.changed" && change.severity === "safe",
    ),
    true,
  );
  assert.equal(
    plan.changes.some(
      (change) => change.code === "resources.memory.decreased" && change.severity === "confirm",
    ),
    true,
  );
});

test("a service removed from tinycloud.json stays unmanaged", () => {
  const current = structuredClone(BASE_CONFIG) as unknown as {
    services: Record<string, unknown>;
  };
  delete current.services.db;

  const plan = compareProject(
    project(current, [servicePlan("web"), servicePlan("db", { managed: false, type: "unmanaged" })]),
    baseline(BASE_CONFIG),
  );
  assert.equal(plan.changes.length, 1);
  assert.equal(plan.changes[0]?.code, "service.removed");
  assert.equal(plan.changes[0]?.severity, "confirm");
  assert.match(plan.changes[0]?.message ?? "", /keeps running as unmanaged/);
});

test("a raw tinycloud.json baseline can be loaded from disk", async () => {
  const directory = await mkdtemp(path.join(tmpdir(), "tinycloud-baseline-"));
  try {
    const file = path.join(directory, "tinycloud.json");
    await writeFile(file, JSON.stringify(BASE_CONFIG), "utf8");
    const loaded = await loadBaseline(file);
    assert.equal(loaded.kind, "config");
    assert.equal(loaded.config?.services.db !== undefined, true);
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});

test("env --check reports missing and empty values without printing them", async () => {
  const directory = await mkdtemp(path.join(tmpdir(), "tinycloud-env-"));
  try {
    const file = path.join(directory, ".env.production");
    await writeFile(file, "PRESENT=value\nEMPTY=\n", "utf8");
    const requirements = [
      { name: "PRESENT", required: true, defaultValue: undefined, referencedBy: [], providedBy: [] },
      { name: "EMPTY", required: true, defaultValue: undefined, referencedBy: [], providedBy: [] },
      { name: "MISSING", required: true, defaultValue: undefined, referencedBy: [], providedBy: [] },
      { name: "OPTIONAL", required: false, defaultValue: undefined, referencedBy: [], providedBy: [] },
    ];

    const report = await checkEnvironmentFile(directory, requirements, ".env.production", false);
    assert.deepEqual(report.counts, { ok: 1, empty: 1, missing: 1 });
    assert.equal(report.valid, false);
    assert.deepEqual(
      report.checks.map((entry) => [entry.name, entry.status]),
      [
        ["EMPTY", "empty"],
        ["MISSING", "missing"],
        ["PRESENT", "ok"],
      ],
    );

    const strict = await checkEnvironmentFile(directory, requirements.slice(0, 1), ".env.production", true);
    assert.equal(strict.valid, true);
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});

test("a resolved compose model expands include and override files", async (t) => {
  const docker = await runCommand("docker", ["compose", "version", "--short"], {
    timeoutMs: 10_000,
  });
  if (!docker.ok) {
    t.skip("Docker Compose is not available");
    return;
  }

  const directory = await mkdtemp(path.join(tmpdir(), "tinycloud-resolve-"));
  try {
    await writeFile(
      path.join(directory, "compose.yaml"),
      [
        "include:",
        "  - compose.db.yaml",
        "services:",
        "  web:",
        "    image: nginx:alpine",
        "    profiles: [prod]",
        "",
      ].join("\n"),
      "utf8",
    );
    await writeFile(
      path.join(directory, "compose.db.yaml"),
      ["services:", "  db:", "    image: postgres:17-alpine", ""].join("\n"),
      "utf8",
    );
    await writeFile(
      path.join(directory, "compose.override.yaml"),
      ["services:", "  web:", "    ports:", '      - "8080:80"', ""].join("\n"),
      "utf8",
    );
    await writeFile(
      path.join(directory, "tinycloud.json"),
      JSON.stringify({
        version: 2,
        compose: "compose.yaml",
        services: {
          web: { type: "app", expose: [{ domain: "app.example.com", port: 80 }] },
          db: { type: "database", engine: "postgres" },
        },
      }),
      "utf8",
    );

    const analysis = await analyzeProject(directory, { resolve: true });
    assert.equal(analysis.valid, true);
    assert.deepEqual(
      analysis.plan.map((entry) => entry.name).sort(),
      ["db", "web"],
    );
    assert.equal(
      analysis.diagnostics.some((entry) => entry.code === "compose.resolved"),
      true,
    );
    assert.equal(
      analysis.plan.find((entry) => entry.name === "web")?.publishedPorts.includes(8080),
      true,
    );
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});
