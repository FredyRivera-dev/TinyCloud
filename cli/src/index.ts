#!/usr/bin/env node
import { Command, Option } from "@commander-js/extra-typings";
import path from "node:path";
import { stdin, stdout } from "node:process";
import { cancel, outro } from "@clack/prompts";
import { CONFIG_FILENAME, CONFIG_VERSION, TinyCloudConfigSchema } from "./schema.js";
import { findComposeFile } from "./compose.js";
import { DOC_FORMATS, renderDocs } from "./docs.js";
import { WizardCancelled, runWizard } from "./wizard.js";
import { configPathFor, formatIssues, pathExists, writeConfig } from "./utils.js";

async function runMinimal(rawDir: string, force: boolean): Promise<void> {
  const targetDir = path.resolve(rawDir);
  const composeName = await findComposeFile(targetDir);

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
}

const program = new Command()
  .name("tinycloud")
  .description("TinyCloud CLI: generate tinycloud.json")
  .version("1.0.0");

program
  .command("init")
  .description("Create tinycloud.json (interactive wizard, or minimal with --yes)")
  .argument("[dir]", "target directory")
  .option("-y, --yes", "skip prompts and write a minimal tinycloud.json", false)
  .option("--force", "overwrite an existing tinycloud.json", false)
  .action(async (dir, options) => {
    const interactive = !options.yes && Boolean(stdin.isTTY && stdout.isTTY);
    try {
      if (interactive) {
        const { targetDir, config } = await runWizard(dir, options.force);
        const written = await writeConfig(targetDir, config);
        outro(`Wrote ${written}`);
        return;
      }
      await runMinimal(dir ?? ".", options.force);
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
  .command("docs")
  .description("Print the tinycloud.json reference (for humans and agents)")
  .addOption(
    new Option("--format <format>", "output format").choices(DOC_FORMATS).default("text"),
  )
  .action((options) => {
    process.stdout.write(renderDocs(options.format));
  });

await program.parseAsync();