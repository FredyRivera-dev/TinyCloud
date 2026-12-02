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
  environmentHint,
  environmentProject,
  inspectProject,
  inspectionPayload,
  validateProject,
} from "./commands.js";
import { DOC_FORMATS, renderDocs } from "./docs.js";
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
  .option("--strict", "treat warnings as errors", false)
  .option("--verbose", "include informational diagnostics", false)
  .action(async (dir, options) => {
    try {
      const analysis = await analyzeProject(dir);
      const result = validateProject(analysis, {
        strict: options.strict,
        verbose: options.verbose,
      });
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
  .action(async (dir, options) => {
    try {
      const analysis = await analyzeProject(dir);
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
  .command("env")
  .description("List environment variables the deployment needs")
  .argument("[dir]", "project directory", ".")
  .addOption(
    new Option("--format <format>", "output format").choices(ENV_FORMATS).default("text"),
  )
  .action(async (dir, options) => {
    try {
      const analysis = await analyzeProject(dir);
      if (analysis.config === undefined || analysis.composePath === undefined) {
        for (const error of analysis.errors) {
          const location = error.path !== undefined ? `${error.path}: ` : "";
          console.error(`${location}${error.message}`);
        }
        process.exitCode = 1;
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
