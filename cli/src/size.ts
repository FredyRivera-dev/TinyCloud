const UNIT_MULTIPLIERS: Record<string, number> = {
  B: 1,
  KiB: 1024,
  MiB: 1024 ** 2,
  GiB: 1024 ** 3,
  TiB: 1024 ** 4,
};

const UNIT_ALIASES: Record<string, string> = {
  "": "B",
  B: "B",
  K: "KiB",
  KB: "KiB",
  KIB: "KiB",
  KI: "KiB",
  M: "MiB",
  MB: "MiB",
  MIB: "MiB",
  MI: "MiB",
  G: "GiB",
  GB: "GiB",
  GIB: "GiB",
  GI: "GiB",
  T: "TiB",
  TB: "TiB",
  TIB: "TiB",
  TI: "TiB",
};

// Canonical form used in tinycloud.json. Zero is not a valid size.
export const BYTE_SIZE_PATTERN =
  /^(?!0+(?:\.0+)?(?:B|KiB|MiB|GiB|TiB)$)\d+(?:\.\d+)?(?:B|KiB|MiB|GiB|TiB)$/;

// Parses a canonical size such as 512MiB into bytes. Returns undefined for
// values that are not valid canonical sizes.
export function parseByteSize(value: string): number | undefined {
  if (!BYTE_SIZE_PATTERN.test(value)) return undefined;
  const match = value.match(/^(\d+(?:\.\d+)?)(B|KiB|MiB|GiB|TiB)$/);
  if (match === null) return undefined;
  const amount = Number(match[1]);
  const multiplier = UNIT_MULTIPLIERS[match[2] ?? ""];
  if (!Number.isFinite(amount) || multiplier === undefined) return undefined;
  return amount * multiplier;
}

// Accepts Compose values such as 512m, 1g or 1073741824 and normalizes them
// to the canonical form used by the schema, for example 512MiB or 1GiB.
export function normalizeByteSize(value: unknown): string | undefined {
  if (typeof value === "number") {
    if (!Number.isFinite(value) || value <= 0) return undefined;
    return `${value}B`;
  }
  if (typeof value !== "string") return undefined;

  const match = value.trim().match(/^(\d+(?:\.\d+)?)\s*([a-zA-Z]*)$/);
  if (match === null) return undefined;

  const amountText = match[1];
  if (amountText === undefined) return undefined;
  const amount = Number(amountText);
  if (!Number.isFinite(amount) || amount <= 0) return undefined;

  const unit = UNIT_ALIASES[(match[2] ?? "").toUpperCase()];
  if (unit === undefined) return undefined;

  return `${amountText}${unit}`;
}
