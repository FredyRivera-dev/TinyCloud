import path from "node:path";
import { access, mkdir, writeFile } from "node:fs/promises";
import { CONFIG_FILENAME, type TinyCloudConfig } from "./schema.js";

export const DEFAULT_DIR = "tinycloud-app";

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

export function formatIssues(
  issues: readonly { path: readonly PropertyKey[]; message: string }[],
): string {
  return issues
    .map((i) => `${i.path.map(String).join(".") || "(root)"}: ${i.message}`)
    .join("; ");
}

export async function writeConfig(targetDir: string, config: TinyCloudConfig): Promise<string> {
  await mkdir(targetDir, { recursive: true });
  const configPath = configPathFor(targetDir);
  await writeFile(configPath, JSON.stringify(config, null, 2) + "\n", "utf8");
  return configPath;
}