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

interface DisplayIssue {
  code?: string;
  path: readonly PropertyKey[];
  message: string;
  keys?: readonly string[];
}

function pathLabel(path: readonly PropertyKey[]): string {
  return path.map(String).join(".") || "(root)";
}

function unknownKeyMessage(base: string, key: string): string {
  if (key === "expose") {
    return `${base}.${key}: "expose" is only valid for app services. Database services are internal-only. Run "tinycloud docs" for details.`;
  }
  return `${base}.${key}: unrecognized key`;
}

export function formatIssues(issues: readonly DisplayIssue[]): string {
  const messages: string[] = [];
  for (const issue of issues) {
    const base = pathLabel(issue.path);
    if (issue.code === "unrecognized_keys" && issue.keys !== undefined) {
      for (const key of issue.keys) messages.push(unknownKeyMessage(base, key));
      continue;
    }
    messages.push(`${base}: ${issue.message}`);
  }
  return messages.join("; ");
}

export async function writeConfig(targetDir: string, config: TinyCloudConfig): Promise<string> {
  await mkdir(targetDir, { recursive: true });
  const configPath = configPathFor(targetDir);
  await writeFile(configPath, JSON.stringify(config, null, 2) + "\n", "utf8");
  return configPath;
}