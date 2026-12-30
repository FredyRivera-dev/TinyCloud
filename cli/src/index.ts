#!/usr/bin/env node
import { Command, Option } from "@commander-js/extra-typings";
import path from "node:path";
import { stdin, stdout } from "node:process";
import { cancel, outro } from "@clack/prompts";
import { CONFIG_FILENAME, CONFIG_VERSION, TinyCloudConfigSchema } from "./schema.js";
import { resolveComposeFile } from "./compose.js";
import { analyzeProject } from "./analyze.js";
import {
  ENV_FORMATS,
  changePlanPayload,
  environmentHint,
  environmentProject,
  inspectProject,
  inspectionPayload,
  renderChangePlan,
  renderEnvCheck,
  validateProject,
  type ValidateOptions,
} from "./commands.js";
import { compareProject, loadBaseline } from "./changes.js";
import { DOC_FORMATS, renderDocs } from "./docs.js";
import { renderDoctor, runDoctor } from "./doctor.js";
import {
  planServerInstall,
  resolveServerInstall,
  runServerBackup,
  runServerCompose,
  runServerInstallPlan,
  runServerRestore,
  serverInstallPlanLines,
  serverLogsArgs,
  serverRestartArgs,
  serverStartArgs,
  serverStatusArgs,
  serverStopArgs,
} from "./server.js";
import { checkEnvironmentFile } from "./env.js";
import { WizardCancelled, runWizard } from "./wizard.js";
import { configPathFor, formatIssues, pathExists, writeConfig } from "./utils.js";

async function runMinimal(
  rawDir: string,
  force: boolean,
  composeOption: string | undefined,
): Promise<string> {
  const targetDir = path.resolve(rawDir);
  const composeName = await resolveComposeFile(targetDir, composeOption);

  const parsed = TinyCloudConfigSchema.safeParse({
    version: CONFIG_VERSION,
    ...(composeName !== undefined ? { compose: composeName } : {}),
  });
  if (!parsed.success) {
    throw new Error(`Invalid ${CONFIG_FILENAME}: ${formatIssues(parsed.error.issues)}`);
  }

  if (!force && (await pathExists(configPathFor(targetDir)))) {
    throw new Error(`${CONFIG_FILENAME} already exists in ${targetDir}. Use --force to overwrite.`);
  }

  await writeConfig(targetDir, parsed.data);
  console.log(`init ${targetDir}`);
  console.log(`  - ${CONFIG_FILENAME}`);
  return targetDir;
}

async function printEnvironmentHint(targetDir: string): Promise<void> {
  const analysis = await analyzeProject(targetDir);
  const hint = environmentHint(analysis);
  if (hint !== undefined) console.log(hint);
}

function normalizeServerVersionArg(args: readonly string[]): string[] {
  if (args[0] !== "server") return [...args];
  const subcommand = args[1];
  if (subcommand !== "install" && subcommand !== "update") return [...args];

  let optionsEnded = false;
  return args.map((arg, index) => {
    if (index < 2) return arg;
    if (!optionsEnded && arg === "--") {
      optionsEnded = true;
      return arg;
    }
    if (optionsEnded) return arg;
    if (arg === "--version") return "--release";
    if (arg.startsWith("--version=")) return `--release=${arg.slice("--version=".length)}`;
    return arg;
  });
}

async function runServerAction(action: () => Promise<number>): Promise<void> {
  try {
    const code = await action();
    if (code !== 0) process.exitCode = code;
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error));
    process.exitCode = 1;
  }
}

const program = new Command()
  .name("tinycloud")
  .description("TinyCloud CLI: generate and validate tinycloud.json, and manage a local TinyCloud server")
  .version("1.0.0");

program
  .command("init")
  .description("Create tinycloud.json (interactive wizard, or minimal with --yes)")
  .argument("[dir]", "target directory")
  .option("-y, --yes", "skip prompts and write a minimal tinycloud.json", false)
  .option("--force", "overwrite an existing tinycloud.json", false)
  .option("--compose <path>", "compose file to use, relative to the target directory")
  .action(async (dir, options) => {
    const interactive = !options.yes && Boolean(stdin.isTTY && stdout.isTTY);
    try {
      if (interactive) {
        const { targetDir, config } = await runWizard(dir, options.force, options.compose);
        const written = await writeConfig(targetDir, config);
        await printEnvironmentHint(targetDir);
        outro(`Wrote ${written}`);
        return;
      }
      const targetDir = await runMinimal(dir ?? ".", options.force, options.compose);
      await printEnvironmentHint(targetDir);
    } catch (error) {
      if (error instanceof WizardCancelled) {
        cancel("Cancelled.");
      } else {
        console.error(error instanceof Error ? error.message : String(error));
      }
      process.exitCode = 1;
    }
  });

program
  .command("validate")
  .description("Validate tinycloud.json against the compose file")
  .argument("[dir]", "project directory", ".")
  .option("--json", "print machine-readable JSON", false)
  .option("--strict", "treat warnings and confirmation changes as errors", false)
  .option("--verbose", "include informational diagnostics", false)
  .option("--baseline <path>", "compare against a tinycloud.json, snapshot or project directory")
  .option("--resolve", "resolve include, extends, profiles and overrides with Docker Compose", false)
  .action(async (dir, options) => {
    try {
      const analysis = await analyzeProject(dir, { resolve: options.resolve });
      const validateOptions: ValidateOptions = {
        strict: options.strict,
        verbose: options.verbose,
      };
      if (options.baseline !== undefined) {
        const baseline = await loadBaseline(options.baseline, { resolve: options.resolve });
        validateOptions.changePlan = compareProject(analysis, baseline);
      }
      const result = validateProject(analysis, validateOptions);
      if (options.json) {
        process.stdout.write(JSON.stringify(result.payload, null, 2) + "\n");
      } else {
        process.stdout.write(result.text);
      }
      if (!result.valid) process.exitCode = 1;
    } catch (error) {
      console.error(error instanceof Error ? error.message : String(error));
      process.exitCode = 1;
    }
  });

program
  .command("inspect")
  .description("Show the deployment plan for a project")
  .argument("[dir]", "project directory", ".")
  .option("--json", "print machine-readable JSON", false)
  .option("--resolve", "resolve include, extends, profiles and overrides with Docker Compose", false)
  .action(async (dir, options) => {
    try {
      const analysis = await analyzeProject(dir, { resolve: options.resolve });
      if (options.json) {
        process.stdout.write(JSON.stringify(inspectionPayload(analysis), null, 2) + "\n");
      } else {
        process.stdout.write(inspectProject(analysis));
      }
      if (!analysis.valid) process.exitCode = 1;
    } catch (error) {
      console.error(error instanceof Error ? error.message : String(error));
      process.exitCode = 1;
    }
  });

program
  .command("diff")
  .description("Compare the project against a baseline and classify each change")
  .argument("[dir]", "project directory", ".")
  .requiredOption(
    "--baseline <path>",
    "baseline tinycloud.json, inspect snapshot or project directory",
  )
  .addOption(
    new Option("--format <format>", "output format")
      .choices(["text", "json"] as const)
      .default("text"),
  )
  .option("--resolve", "resolve include, extends, profiles and overrides with Docker Compose", false)
  .option("--strict", "exit with an error when confirmation changes exist", false)
  .action(async (dir, options) => {
    try {
      const analysis = await analyzeProject(dir, { resolve: options.resolve });
      if (analysis.config === undefined) {
        for (const error of analysis.errors) {
          const location = error.path !== undefined ? `${error.path}: ` : "";
          console.error(`${location}${error.message}`);
        }
        process.exitCode = 1;
        return;
      }
      const baseline = await loadBaseline(options.baseline, { resolve: options.resolve });
      const plan = compareProject(analysis, baseline);
      if (options.format === "json") {
        process.stdout.write(
          JSON.stringify(changePlanPayload(plan, analysis.root), null, 2) + "\n",
        );
      } else {
        process.stdout.write(renderChangePlan(plan, analysis.root));
      }
      if (!analysis.valid || plan.blocked || (options.strict && plan.requiresConfirmation)) {
        process.exitCode = 1;
      }
    } catch (error) {
      console.error(error instanceof Error ? error.message : String(error));
      process.exitCode = 1;
    }
  });

program
  .command("doctor")
  .description("Check the host, Docker and project before deploying")
  .argument("[dir]", "project directory", ".")
  .option("--json", "print machine-readable JSON", false)
  .option("--strict", "treat warnings as errors", false)
  .option("--no-resolve", "skip Docker Compose model resolution")
  .action(async (dir, options) => {
    try {
      const report = await runDoctor(dir, {
        resolve: options.resolve,
        strict: options.strict,
      });
      if (options.json) {
        process.stdout.write(JSON.stringify(report, null, 2) + "\n");
      } else {
        process.stdout.write(renderDoctor(report));
      }
      if (!report.valid) process.exitCode = 1;
    } catch (error) {
      console.error(error instanceof Error ? error.message : String(error));
      process.exitCode = 1;
    }
  });

program
  .command("env")
  .description("List environment variables the deployment needs")
  .argument("[dir]", "project directory", ".")
  .addOption(
    new Option("--format <format>", "output format").choices(ENV_FORMATS).default("text"),
  )
  .option("--resolve", "resolve include, extends, profiles and overrides with Docker Compose", false)
  .option("--check <file>", "check a candidate env file without printing values")
  .option("--strict", "treat empty required variables as errors when using --check", false)
  .action(async (dir, options) => {
    try {
      const analysis = await analyzeProject(dir, { resolve: options.resolve });
      if (analysis.config === undefined || analysis.composePath === undefined) {
        for (const error of analysis.errors) {
          const location = error.path !== undefined ? `${error.path}: ` : "";
          console.error(`${location}${error.message}`);
        }
        process.exitCode = 1;
        return;
      }
      if (options.check !== undefined) {
        if (options.format === "example") {
          throw new Error("--check cannot be combined with --format example");
        }
        const report = await checkEnvironmentFile(
          analysis.root,
          analysis.environment.requirements,
          options.check,
          options.strict,
        );
        if (options.format === "json") {
          process.stdout.write(JSON.stringify(report, null, 2) + "\n");
        } else {
          process.stdout.write(renderEnvCheck(report));
        }
        if (!report.valid) process.exitCode = 1;
        return;
      }
      process.stdout.write(environmentProject(analysis, options.format));
    } catch (error) {
      console.error(error instanceof Error ? error.message : String(error));
      process.exitCode = 1;
    }
  });

const server = program
  .command("server")
  .description(
    "Manage the local TinyCloud server installation on this host (Docker Compose only, no API)",
  );

server
  .command("install")
  .description("Install or reinstall the local TinyCloud server through install/full.sh")
  .option("--install-dir <path>", "server install directory")
  .option("--release <version>", "release to install: main, latest or X.Y.Z (also accepted as --version)")
  .option("--dry-run", "print the install plan without running it", false)
  .action(async (options) =>
    runServerAction(async () => {
      const plan = await planServerInstall({
        installDir: options.installDir,
        ...(options.release ? { version: options.release } : {}),
      });
      process.stdout.write(serverInstallPlanLines(plan).join("\n") + "\n");
      if (options.dryRun) return 0;
      return await runServerInstallPlan(plan);
    }),
  );

server
  .command("start")
  .description("Start the local TinyCloud server")
  .option("--install-dir <path>", "server install directory")
  .option("--build", "rebuild images before starting", false)
  .action(async (options) =>
    runServerAction(async () => {
      const install = await resolveServerInstall({ installDir: options.installDir });
      return await runServerCompose(install, serverStartArgs({ build: options.build }));
    }),
  );

server
  .command("stop")
  .description("Stop the local TinyCloud server containers (volumes are preserved)")
  .option("--install-dir <path>", "server install directory")
  .option("--timeout <seconds>", "seconds to wait for containers to stop")
  .action(async (options) =>
    runServerAction(async () => {
      const install = await resolveServerInstall({ installDir: options.installDir });
      return await runServerCompose(
        install,
        serverStopArgs({ timeout: options.timeout }),
      );
    }),
  );

server
  .command("restart")
  .description("Restart the local TinyCloud server containers")
  .option("--install-dir <path>", "server install directory")
  .option("--build", "rebuild images while restarting", false)
  .action(async (options) =>
    runServerAction(async () => {
      const install = await resolveServerInstall({ installDir: options.installDir });
      return await runServerCompose(
        install,
        serverRestartArgs({ build: options.build }),
      );
    }),
  );

server
  .command("status")
  .description("Show the status of the local TinyCloud server containers")
  .option("--install-dir <path>", "server install directory")
  .option("--json", "print docker compose ps as JSON", false)
  .action(async (options) =>
    runServerAction(async () => {
      const install = await resolveServerInstall({ installDir: options.installDir });
      return await runServerCompose(
        install,
        serverStatusArgs({ json: options.json }),
      );
    }),
  );

server
  .command("logs")
  .description("Show logs from the local TinyCloud server containers")
  .argument("[service]", "compose service name")
  .option("--install-dir <path>", "server install directory")
  .option("-f, --follow", "follow log output", false)
  .option("--tail <value>", "number of lines to show, or all", "100")
  .action(async (service, options) =>
    runServerAction(async () => {
      const install = await resolveServerInstall({ installDir: options.installDir });
      return await runServerCompose(
        install,
        serverLogsArgs(service, {
          follow: options.follow,
          tail: options.tail,
        }),
      );
    }),
  );

server
  .command("backup")
  .description("Create a Postgres backup now (local backup volume, plus S3 when configured)")
  .option("--install-dir <path>", "server install directory")
  .action(async (options) =>
    runServerAction(async () => {
      const install = await resolveServerInstall({ installDir: options.installDir });
      return await runServerBackup(install);
    }),
  );

server
  .command("restore")
  .description("Restore the Postgres database from a backup (stops the app containers during restore)")
  .argument("[backup]", "host backup path or a backup filename in the backup volume")
  .option("--install-dir <path>", "server install directory")
  .option("--remote <key>", "restore a backup key from the configured S3 bucket")
  .option("--yes", "confirm overwriting the current database", false)
  .action(async (backup, options) =>
    runServerAction(async () => {
      const install = await resolveServerInstall({ installDir: options.installDir });
      return await runServerRestore(install, {
        ...(backup ? { backup } : {}),
        ...(options.remote ? { remoteKey: options.remote } : {}),
        yes: options.yes,
      });
    }),
  );

server
  .command("update")
  .description("Update the local TinyCloud server through install/full.sh (the .env is preserved)")
  .option("--install-dir <path>", "server install directory")
  .option("--release <version>", "release to install: main, latest or X.Y.Z (also accepted as --version)")
  .option("--dry-run", "print the update plan without running it", false)
  .action(async (options) =>
    runServerAction(async () => {
      const plan = await planServerInstall({
        installDir: options.installDir,
        ...(options.release ? { version: options.release } : {}),
      });
      process.stdout.write(serverInstallPlanLines(plan).join("\n") + "\n");
      if (options.dryRun) return 0;
      return await runServerInstallPlan(plan);
    }),
  );

program
  .command("docs")
  .description("Print the tinycloud.json reference (for humans and agents)")
  .addOption(
    new Option("--format <format>", "output format").choices(DOC_FORMATS).default("text"),
  )
  .action((options) => {
    process.stdout.write(renderDocs(options.format));
  });

await program.parseAsync(normalizeServerVersionArg(process.argv.slice(2)), {
  from: "user",
});
