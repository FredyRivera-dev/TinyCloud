import assert from "node:assert/strict";
import { chmod, mkdtemp, mkdir, readFile, rm, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import test from "node:test";
import {
  composeArgs,
  defaultServerInstallDir,
  planServerInstall,
  resolveServerInstall,
  runServerCompose,
  runServerInstallPlan,
  runServerProcess,
  serverLogsArgs,
  serverRestartArgs,
  serverStartArgs,
  serverStatusArgs,
  serverStopArgs,
  type ServerInstall,
} from "../src/server.js";

async function tempRoot(t: { after: (fn: () => Promise<void>) => void }): Promise<string> {
  const root = await mkdtemp(path.join(tmpdir(), "tinycloud-server-test-"));
  t.after(async () => {
    await rm(root, { recursive: true, force: true });
  });
  return root;
}

async function createInstall(
  root: string,
  options: { version?: string; withInstaller?: boolean } = {},
): Promise<ServerInstall> {
  const installDir = path.join(root, "install");
  const appDir = path.join(installDir, "app");
  await mkdir(path.join(appDir, "docker"), { recursive: true });
  await writeFile(path.join(appDir, "docker", "docker.prod.full.yml"), "services: {}\n");
  await writeFile(path.join(installDir, ".env"), "JWT_SECRET=test\n");
  if (options.version) {
    await writeFile(path.join(installDir, "VERSION"), `${options.version}\n`);
  }
  if (options.withInstaller) {
    await mkdir(path.join(appDir, "install"), { recursive: true });
    await writeFile(
      path.join(appDir, "install", "full.sh"),
      "#!/usr/bin/env bash\ntrue\n",
    );
  }
  return {
    installDir,
    appDir,
    envFile: path.join(installDir, ".env"),
    composeFile: path.join(appDir, "docker", "docker.prod.full.yml"),
    ...(options.version ? { version: options.version } : {}),
  };
}

test("defaultServerInstallDir follows root, XDG and explicit overrides", () => {
  assert.equal(defaultServerInstallDir({ uid: 0, homeDir: "/home/test" }), "/opt/tinycloud");
  assert.equal(
    defaultServerInstallDir({ uid: 1000, homeDir: "/home/test" }),
    "/home/test/.local/share/tinycloud",
  );
  assert.equal(
    defaultServerInstallDir({
      uid: 1000,
      homeDir: "/home/test",
      env: { XDG_DATA_HOME: "/tmp/xdg" },
    }),
    "/tmp/xdg/tinycloud",
  );
  assert.equal(
    defaultServerInstallDir({ installDir: "relative/server" }),
    path.resolve("relative/server"),
  );
  assert.equal(
    defaultServerInstallDir({ env: { TINYCLOUD_INSTALL_DIR: "/srv/tinycloud" } }),
    "/srv/tinycloud",
  );
});

test("resolveServerInstall accepts a valid explicit installation", async (t) => {
  const root = await tempRoot(t);
  const expected = await createInstall(root, { version: "1.2.3" });
  const resolved = await resolveServerInstall({ installDir: expected.installDir });
  assert.deepEqual(resolved, expected);
});

test("resolveServerInstall rejects a missing explicit installation", async (t) => {
  const root = await tempRoot(t);
  await assert.rejects(
    resolveServerInstall({ installDir: path.join(root, "missing") }),
    /No TinyCloud server installation found/,
  );
});

test("composeArgs pins the env file, project directory and compose file", async (t) => {
  const root = await tempRoot(t);
  const install = await createInstall(root);
  assert.deepEqual(composeArgs(install, ["ps"]), [
    "compose",
    "--env-file",
    install.envFile,
    "--project-directory",
    install.appDir,
    "-f",
    install.composeFile,
    "ps",
  ]);
});

test("server action argument builders stay strict", () => {
  assert.deepEqual(serverStartArgs(), ["up", "-d"]);
  assert.deepEqual(serverStartArgs({ build: true }), ["up", "-d", "--build"]);
  assert.deepEqual(serverStopArgs(), ["stop"]);
  assert.deepEqual(serverStopArgs({ timeout: "5" }), ["stop", "--time", "5"]);
  assert.throws(() => serverStopArgs({ timeout: "-1" }), /non-negative integer/);
  assert.deepEqual(serverRestartArgs(), ["restart"]);
  assert.deepEqual(serverRestartArgs({ build: true }), ["up", "-d", "--build"]);
  assert.deepEqual(serverStatusArgs({ json: true }), ["ps", "--format", "json"]);
  assert.deepEqual(serverLogsArgs("api", { follow: true, tail: "50" }), [
    "logs",
    "--follow",
    "--tail",
    "50",
    "api",
  ]);
  assert.throws(() => serverLogsArgs("--help"), /Invalid service name/);
  assert.throws(() => serverLogsArgs("api", { tail: "many" }), /--tail must be/);
});

test("planServerInstall reuses the local installer and installed version", async (t) => {
  const root = await tempRoot(t);
  const install = await createInstall(root, {
    version: "1.2.3",
    withInstaller: true,
  });
  const plan = await planServerInstall({ installDir: install.installDir });
  assert.equal(plan.source, "local");
  assert.equal(plan.scriptPath, path.join(install.appDir, "install", "full.sh"));
  assert.deepEqual(plan.scriptArgs, [
    "--install-dir",
    install.installDir,
    "--version",
    "1.2.3",
  ]);
});

test("planServerInstall downloads latest for a fresh install", async (t) => {
  const root = await tempRoot(t);
  const installDir = path.join(root, "fresh");
  const plan = await planServerInstall({ installDir });
  assert.equal(plan.source, "download");
  assert.equal(
    plan.downloadUrl,
    "https://github.com/FredyRivera-dev/tinycloud/releases/latest/download/install-full.sh",
  );
  assert.deepEqual(plan.scriptArgs, ["--install-dir", installDir]);
});

test("runServerInstallPlan downloads, executes and cleans up the installer", async (t) => {
  const root = await tempRoot(t);
  const installDir = path.join(root, "fresh");
  const plan = await planServerInstall({ installDir, version: "v1.2.3" });
  assert.equal(
    plan.downloadUrl,
    "https://github.com/FredyRivera-dev/tinycloud/releases/download/v1.2.3/install-full.sh",
  );

  let capturedScript = "";
  const code = await runServerInstallPlan(plan, {
    fetchFn: async () =>
      ({
        ok: true,
        status: 200,
        text: async () => "#!/usr/bin/env bash\necho installed\n",
      }) as Response,
    runProcess: async (command, args) => {
      assert.equal(command, "bash");
      capturedScript = await readFile(args[0] ?? "", "utf8");
      assert.deepEqual(args.slice(1), [
        "--install-dir",
        installDir,
        "--version",
        "1.2.3",
      ]);
      return 0;
    },
  });

  assert.equal(code, 0);
  assert.match(capturedScript, /echo installed/);
});

test("runServerCompose delegates to docker with a sanitized environment", async (t) => {
  const root = await tempRoot(t);
  const install = await createInstall(root, { version: "1.2.3" });
  const binDir = path.join(root, "bin");
  const argsFile = path.join(root, "docker-args.txt");
  await mkdir(binDir, { recursive: true });
  const dockerPath = path.join(binDir, "docker");
  await writeFile(
    dockerPath,
    [
      "#!/bin/sh",
      "printf '%s\\n' \"$@\" > \"$DOCKER_ARGS_FILE\"",
      "printf 'compose_file=%s\\n' \"${COMPOSE_FILE:-unset}\" >> \"$DOCKER_ARGS_FILE\"",
      "exit 7",
      "",
    ].join("\n"),
  );
  await chmod(dockerPath, 0o755);

  const code = await runServerCompose(install, ["ps"], {
    env: {
      ...process.env,
      PATH: `${binDir}:${process.env.PATH ?? ""}`,
      COMPOSE_FILE: "bad.yml",
      DOCKER_ARGS_FILE: argsFile,
    },
  });

  assert.equal(code, 7);
  const lines = (await readFile(argsFile, "utf8")).trim().split("\n");
  assert.deepEqual(lines.slice(0, -1), composeArgs(install, ["ps"]));
  assert.equal(lines.at(-1), "compose_file=unset");
});

test("runServerProcess reports a missing executable", async () => {
  await assert.rejects(
    runServerProcess("tinycloud-definitely-missing-command", []),
    /not installed or not in PATH/,
  );
});
