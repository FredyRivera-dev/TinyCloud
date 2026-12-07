export const ENV_NAME_PATTERN = /^[A-Za-z_][A-Za-z0-9_]*$/;

export type EnvPair = { name: string; value: string };

/** Parses the text of a .env file into name and value pairs. */
export function parseDotenv(text: string): EnvPair[] {
  const pairs: EnvPair[] = [];
  for (const rawLine of text.replace(/^\uFEFF/, "").split(/\r?\n/)) {
    let line = rawLine.trim();
    if (!line || line.startsWith("#")) continue;
    if (line.startsWith("export ")) line = line.slice(7).trim();
    const eq = line.indexOf("=");
    if (eq <= 0) continue;
    const name = line.slice(0, eq).trim();
    let value = line.slice(eq + 1).trim();
    const quote = value[0];
    if ((quote === '"' || quote === "'") && value.length >= 2) {
      const end = value.lastIndexOf(quote);
      if (end > 0) {
        value = value.slice(1, end);
        if (quote === '"') value = value.replace(/\\n/g, "\n").replace(/\\"/g, '"');
      }
    } else {
      const hash = value.search(/\s#/);
      if (hash >= 0) value = value.slice(0, hash).trim();
    }
    pairs.push({ name, value });
  }
  return pairs;
}

export function looksLikeDotenv(text: string): boolean {
  return /\n/.test(text.trim()) || /^[A-Za-z_][A-Za-z0-9_]*\s*=/.test(text.trim());
}
