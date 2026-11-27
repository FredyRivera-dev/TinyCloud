import path from "node:path";
import { access } from "node:fs/promises";
import { stdin as input, stdout as output } from "node:process";
import { createInterface } from "node:readline/promises";
import { CONFIG_FILENAME } from "./schema.js";

export const DEFAULT_DIR = "tinycloud-app";

export async function promptForDir(): Promise<string> {
  if (!input.isTTY) return ".";
  const rl = createInterface({ input, output });
  try {
    const answer = await rl.question(`Target directory (./${DEFAULT_DIR}): `);
    const trimmed = answer.trim();
    return trimmed === "" ? DEFAULT_DIR : trimmed;
  } finally {
    rl.close();
  }
}

export async function pathExists(p: string): Promise<boolean> {
  try {
    await access(p);
    return true;
  } catch {
    return false;
  }
}

export function configPathFor(targetDir: string): string {
  return path.join(targetDir, CONFIG_FILENAME);
}