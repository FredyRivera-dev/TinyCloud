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

const program = new Command()
  .name("tinycloud")
  .description("TinyCloud CLI: generate and validate tinycloud.json")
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

program
  .command("docs")
  .description("Print the tinycloud.json reference (for humans and agents)")
  .addOption(
    new Option("--format <format>", "output format").choices(DOC_FORMATS).default("text"),
  )
  .action((options) => {
    process.stdout.write(renderDocs(options.format));
  });

await program.parseAsync();
