#!/usr/bin/env node
import { Command } from "@commander-js/extra-typings";
import path from "node:path";
import { mkdir, writeFile } from "node:fs/promises";
import {
  CONFIG_FILENAME,
  CONFIG_VERSION,
  TinyCloudConfigSchema,
} from "./schema.js";
import { configPathFor, pathExists, promptForDir } from "./utils.js";

const program = new Command()
  .name("tinycloud")
  .description("TinyCloud CLI: generate tinycloud.json")
  .version("1.0.0");

program
  .command("init")
  .description("Create tinycloud.json in a folder")
  .argument("[dir]", "target directory (prompted when omitted)")
  .option("--force", "overwrite if the target already exists", false)
  .action(async (dir, options) => {
    const rawDir = dir ?? (await promptForDir());
    const targetDir = path.resolve(rawDir);

    const parsed = TinyCloudConfigSchema.safeParse({
      version: CONFIG_VERSION,
    });
    if (!parsed.success) {
      const msg = parsed.error.issues.map((i) => `${i.path.join(".")}: ${i.message}`).join("; ");
      console.error(`Invalid ${CONFIG_FILENAME}: ${msg}`);
      process.exitCode = 1;
      return;
    }

    const configPath = configPathFor(targetDir);

    if (!options.force && (await pathExists(configPath))) {
      console.error(`${CONFIG_FILENAME} already exists in ${targetDir}. Use --force to overwrite.`);
      process.exitCode = 1;
      return;
    }

    await mkdir(targetDir, { recursive: true });
    await writeFile(configPath, JSON.stringify(parsed.data, null, 2) + "\n", "utf8");

    console.log(`init ${targetDir}`);
    console.log(`  - ${CONFIG_FILENAME}`);
  });

await program.parseAsync();