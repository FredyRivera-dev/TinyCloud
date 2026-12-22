export type InstallerKind = "full" | "cli";

export type ResolvedVersion =
  | { type: "branch"; branch: string; cacheKey: string }
  | { type: "latest"; cacheKey: string }
  | { type: "release"; version: string; tag: string; cacheKey: string };

export interface InstallerEnv {
  GITHUB_REPO?: string;
}

const DEFAULT_REPO = "FredyRivera-dev/tinycloud";
const RELEASE_VERSION_PATTERN =
  /^\d+\.\d+\.\d+(?:[-+][0-9A-Za-z.-]+)?$/;
const REPO_PATTERN = /^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/;

const ASSETS: Record<InstallerKind, { script: string; sourcePath: string }> = {
  full: { script: "install-full.sh", sourcePath: "install/full.sh" },
  cli: { script: "install-cli.sh", sourcePath: "install/cli.sh" },
};

export function parseInstallerPath(pathname: string): InstallerKind | null {
  const segments = pathname.split("/").filter(Boolean);
  if (segments.length !== 2 || segments[0] !== "installer") {
    return null;
  }
  switch (segments[1]) {
    case "full":
    case "full.sh":
      return "full";
    case "cli":
    case "cli.sh":
      return "cli";
    default:
      return null;
  }
}

export function parseVersion(raw: string | null): ResolvedVersion | null {
  const value = raw?.trim() ?? "";
  if (value === "" || value === "latest") {
    return { type: "latest", cacheKey: "latest" };
  }
  if (value === "main" || value === "master") {
    return { type: "branch", branch: value, cacheKey: value };
  }
  const version = value.startsWith("v") && /^\d/.test(value.slice(1))
    ? value.slice(1)
    : value;
  if (!RELEASE_VERSION_PATTERN.test(version)) {
    return null;
  }
  return { type: "release", version, tag: `v${version}`, cacheKey: version };
}

export function upstreamUrl(
  repo: string,
  kind: InstallerKind,
  resolved: ResolvedVersion,
): string {
  const asset = ASSETS[kind];
  switch (resolved.type) {
    case "branch":
      return `https://raw.githubusercontent.com/${repo}/${resolved.branch}/${asset.sourcePath}`;
    case "latest":
      return `https://github.com/${repo}/releases/latest/download/${asset.script}`;
    case "release":
      return `https://github.com/${repo}/releases/download/${resolved.tag}/${asset.script}`;
  }
}

function cacheControlFor(resolved: ResolvedVersion): string {
  // Pinned releases never change. Branch and latest move, so keep them fresh.
  return resolved.type === "release"
    ? "public, max-age=31536000, immutable"
    : "public, max-age=60";
}

function textResponse(
  body: string,
  status: number,
  headers: Record<string, string> = {},
): Response {
  return new Response(body, {
    status,
    headers: {
      "Content-Type": "text/plain; charset=utf-8",
      "X-Content-Type-Options": "nosniff",
      ...headers,
    },
  });
}

function jsonResponse(
  body: unknown,
  status: number,
  headers: Record<string, string> = {},
): Response {
  return new Response(`${JSON.stringify(body)}\n`, {
    status,
    headers: {
      "Content-Type": "application/json; charset=utf-8",
      "X-Content-Type-Options": "nosniff",
      // Release metadata is public and read only, so any origin may read it.
      "Access-Control-Allow-Origin": "*",
      ...headers,
    },
  });
}

export interface ReleaseInfo {
  version: string;
  tag: string;
  release_url: string;
  installers: Record<InstallerKind, string>;
  update: Record<InstallerKind, string>;
}

export function releaseInfo(
  origin: string,
  repo: string,
  version: string,
): ReleaseInfo {
  return {
    version,
    tag: `v${version}`,
    release_url: `https://github.com/${repo}/releases/tag/v${version}`,
    installers: {
      full: `${origin}/installer/full`,
      cli: `${origin}/installer/cli`,
    },
    update: {
      full: `curl -fsSL ${origin}/installer/full | bash`,
      cli: `curl -fsSL ${origin}/installer/cli | bash`,
    },
  };
}

export function parseLatestReleaseLocation(location: string | null): string | null {
  if (!location) return null;
  let pathname: string;
  try {
    pathname = new URL(location, "https://github.com").pathname;
  } catch {
    return null;
  }
  const marker = "/releases/tag/";
  const index = pathname.lastIndexOf(marker);
  if (index === -1) return null;
  let rawTag: string;
  try {
    rawTag = decodeURIComponent(pathname.slice(index + marker.length)).replace(
      /\/$/,
      "",
    );
  } catch {
    return null;
  }
  if (rawTag === "" || rawTag.includes("/")) return null;
  const version = rawTag.startsWith("v") ? rawTag.slice(1) : rawTag;
  return RELEASE_VERSION_PATTERN.test(version) ? version : null;
}

export async function latestReleaseVersion(
  repo: string,
  fetcher: typeof fetch = fetch,
): Promise<string | null> {
  try {
    const response = await fetcher(
      `https://github.com/${repo}/releases/latest`,
      {
        method: "HEAD",
        redirect: "manual",
        headers: { "User-Agent": "TinyCloud-Installer-Worker" },
      },
    );
    return parseLatestReleaseLocation(response.headers.get("Location"));
  } catch {
    return null;
  }
}

export function installerHelp(origin: string, version: string | null): string {
  const exampleVersion = version ?? "latest";
  const pinExample = version ? `v=${version}` : "v=X.Y.Z";
  return [
    "TinyCloud installers",
    "",
    "Full server install (Linux, Docker required, includes the TinyCloud CLI):",
    `  curl -fsSL ${origin}/installer/full | bash`,
    `  curl -fsSL ${origin}/installer/full?v=${exampleVersion} | bash`,
    "",
    "CLI install for laptops and CI (Node.js 20+ required):",
    `  curl -fsSL ${origin}/installer/cli | bash`,
    `  curl -fsSL ${origin}/installer/cli?v=${exampleVersion} | bash`,
    "",
    "Versions: omit v for the latest release, use v=main for the development",
    `branch, or pin an exact release with ${pinExample}.`,
    "",
  ].join("\n");
}

export default {
  async fetch(
    request: Request,
    env: InstallerEnv,
    ctx: ExecutionContext,
  ): Promise<Response> {
    const url = new URL(request.url);

    if (request.method === "OPTIONS") {
      return textResponse("Method not allowed\n", 405, { Allow: "GET, HEAD" });
    }
    if (request.method !== "GET" && request.method !== "HEAD") {
      return textResponse("Method not allowed\n", 405, { Allow: "GET, HEAD" });
    }

    if (url.pathname === "/healthz") {
      return textResponse("ok\n", 200);
    }

    const repo = env.GITHUB_REPO?.trim() || DEFAULT_REPO;

    // Public release metadata for the TinyCloud web UI. The API of each
    // instance proxies it and compares it with the installed version; it is
    // intentionally unauthenticated because it only exposes public releases.
    if (url.pathname === "/releases/latest") {
      if (!REPO_PATTERN.test(repo)) {
        return jsonResponse({ error: "installer_misconfigured" }, 500);
      }
      const version = await latestReleaseVersion(repo);
      if (!version) {
        return jsonResponse({ error: "release_unavailable" }, 503, {
          "Cache-Control": "public, max-age=30",
        });
      }
      return jsonResponse(releaseInfo(url.origin, repo, version), 200, {
        "Cache-Control": "public, max-age=60",
      });
    }

    const kind = parseInstallerPath(url.pathname);
    if (!kind) {
      if (url.pathname === "/" || url.pathname === "/installer") {
        if (!REPO_PATTERN.test(repo)) {
          return textResponse("Installer misconfigured\n", 500);
        }
        const version = await latestReleaseVersion(repo);
        return textResponse(installerHelp(url.origin, version), 200, {
          "Cache-Control": "public, max-age=60",
        });
      }
      return textResponse("Not found\n", 404);
    }

    if (!REPO_PATTERN.test(repo)) {
      return textResponse("Installer misconfigured\n", 500);
    }

    const resolved = parseVersion(url.searchParams.get("v"));
    if (!resolved) {
      return textResponse(
        "Invalid version. Expected main, latest or X.Y.Z\n",
        400,
      );
    }

    const cacheKey = new Request(
      `https://installer.invalid/${kind}/${resolved.cacheKey}`,
      { method: "GET" },
    );
    const cache = caches.default;

    if (request.method === "GET") {
      const cached = await cache.match(cacheKey);
      if (cached) {
        return cached;
      }
    }

    let upstream: Response;
    try {
      upstream = await fetch(upstreamUrl(repo, kind, resolved), {
        headers: {
          Accept: "text/plain;q=0.9, */*;q=0.1",
          "User-Agent": "TinyCloud-Installer-Worker",
        },
        redirect: "follow",
      });
    } catch {
      return textResponse("Failed to reach GitHub\n", 502);
    }

    if (!upstream.ok) {
      // A real 404 matters: `curl -f ... | bash` must abort instead of
      // executing an error message.
      return textResponse(`Version not found: ${resolved.cacheKey}\n`, 404);
    }

    const headers = new Headers();
    headers.set("Content-Type", "text/x-shellscript; charset=utf-8");
    headers.set("X-Content-Type-Options", "nosniff");
    headers.set("Cache-Control", cacheControlFor(resolved));
    headers.set("X-TinyCloud-Version", resolved.cacheKey);
    headers.set("X-TinyCloud-Installer", kind);
    const upstreamLength = upstream.headers.get("Content-Length");
    if (upstreamLength) {
      headers.set("Content-Length", upstreamLength);
    }

    const response =
      request.method === "HEAD"
        ? new Response(null, { status: 200, headers })
        : new Response(upstream.body, { status: 200, headers });

    if (request.method === "GET") {
      ctx.waitUntil(cache.put(cacheKey, response.clone()));
    }
    return response;
  },
};
