import { useAuthStore } from "@/lib/auth-store";

const rawUrl =
  (process.env.NEXT_PUBLIC_API_URL as string) ||
  (process.env.API_URL as string) ||
  "";
export const API_URL =
  rawUrl.replace(/^["']|["']$/g, "").replace(/\/$/, "") || "/api";

export type GlobalRole = "admin" | "user";
export type ProjectRole = "owner" | "member";
export type RuntimeState = "running" | "paused";

export type User = {
  id: string;
  /** Only present for yourself and for admins. */
  email?: string;
  username: string;
  display_name: string;
  role: GlobalRole;
  created_at?: string;
  /** Present when an admin suspended the account. */
  disabled_at?: string;
};

export type Project = {
  id: string;
  name: string;
  slug: string;
  description: string;
  created_by: string | null;
  created_at: string;
  updated_at: string;
  member_count: number;
  /** Null only for global admins who are not members of the project. */
  my_role: ProjectRole | null;
  /** Desired state. A paused project rejects deployments with a 409. */
  runtime_state: RuntimeState;
};

export type Member = {
  id: string;
  username: string;
  display_name: string;
  role: GlobalRole;
  project_role: ProjectRole;
  added_at: string;
};

export type HostSample = {
  sampled_at: string;
  hostname: string;
  cpu_usage_pct: number;
  cpu_load_1: number;
  cpu_load_5: number;
  cpu_load_15: number;
  ncpu: number;
  mem_total_mb: number;
  mem_used_mb: number;
  mem_available_mb: number;
  disk_total_gb: number;
  disk_used_gb: number;
  uptime_seconds: number;
};

export type StatsCounts = {
  users: number;
  projects: number;
  members: number;
};

export type InfraVolumeUsage = {
  bytes: number;
  volumes: number;
};

export type ProjectUsageSnapshot = {
  project_id: string;
  project_name: string;
  project_slug: string;
  cpu_pct: number;
  mem_used_bytes: number;
  volume_bytes: number;
  containers: number;
  running: number;
};

export type StatsOverview = {
  host: HostSample;
  counts: StatsCounts;
  infra: ProjectInstance[];
  infra_volumes: InfraVolumeUsage;
  projects: ProjectUsageSnapshot[];
  deployer_online: boolean;
};

export type DailyHostSample = {
  day: string;
  avg_cpu_pct: number;
  max_cpu_pct: number;
  avg_mem_used_mb: number;
  max_mem_used_mb: number;
  avg_disk_used_gb: number;
  max_disk_used_gb: number;
  samples: number;
};

export type DailyInfraSample = {
  day: string;
  service: string;
  avg_cpu_pct: number;
  max_cpu_pct: number;
  avg_mem_used_mb: number;
  max_mem_used_mb: number;
  samples: number;
};

export type DailyProjectSample = {
  day: string;
  project_id: string;
  project_name: string;
  project_slug: string;
  avg_cpu_pct: number;
  max_cpu_pct: number;
  avg_mem_used_mb: number;
  max_mem_used_mb: number;
  avg_volume_bytes: number;
  max_volume_bytes: number;
  samples: number;
};

export type StatsHistory = {
  days: number;
  tz: string;
  host: DailyHostSample[];
  infra: DailyInfraSample[];
  projects: DailyProjectSample[];
};

export type QueueBreakdown = {
  queued: number;
  running: number;
  awaiting_confirmation: number;
};

export type DeployerLoopMetric = {
  action: string;
  count: number;
};

export type HTTPRouteMetric = {
  method: string;
  route: string;
  requests: number;
  client_errors: number;
  server_errors: number;
  avg_duration_ms: number;
};

export type StatsMetrics = {
  captured_at: string;
  api: {
    version: string;
    go_version: string;
    uptime_seconds: number;
    goroutines: number;
    memory_bytes: number;
    requests_total: number;
    requests_in_flight: number;
    client_errors_total: number;
    server_errors_total: number;
    avg_request_duration_ms: number;
    sse_streams_active: number;
    sse_streams_rejected_total: number;
  };
  deployer: {
    configured: boolean;
    reachable: boolean;
    version: string;
    heartbeat_at: string | null;
    heartbeat_success_total: number;
    heartbeat_failure_total: number;
    workers: number;
    active_deployments: number;
    active_commands: number;
    loops: DeployerLoopMetric[];
  };
  database: {
    connections_acquired: number;
    connections_idle: number;
    connections_total: number;
    connections_max: number;
  };
  queues: {
    collection_ok: boolean;
    deployments: QueueBreakdown;
    commands: QueueBreakdown;
    database_jobs: QueueBreakdown;
    cancellations_pending: {
      deployments: number;
      commands: number;
    };
    leases_expired: {
      deployments: number;
      commands: number;
      database_jobs: number;
    };
    deployers_online: number;
  };
  backups: {
    last_success_at: string | null;
    last_duration_seconds: number;
    success_total: number;
    failure_total: number;
  };
  http_routes: HTTPRouteMetric[];
};

type ApiError = {
  error: string;
  message: string;
};

export type ConfigValidationIssue = {
  path?: string;
  message: string;
};

export type ApiRequestError = Error & {
  status?: number;
  code?: string;
  errors?: ConfigValidationIssue[];
  warnings?: ConfigValidationIssue[];
};

function getAuthHeader(): Record<string, string> {
  const token = useAuthStore.getState().token;
  if (!token) return {};
  return { Authorization: `Bearer ${token}` };
}

async function handleUnauthorized(res: Response) {
  if (res.status === 401) {
    useAuthStore.getState().clearSession();
    if (typeof window !== "undefined") {
      // eslint-disable-next-line @next/next/no-location-assign-relative-destination
      window.location.href = "/login";
    }
  }
}

async function parseError(res: Response, fallback: string): Promise<ApiRequestError> {
  let msg = fallback;
  let code: string | undefined;
  let errors: ConfigValidationIssue[] | undefined;
  let warnings: ConfigValidationIssue[] | undefined;
  try {
    const j = (await res.json()) as Partial<ApiError> & {
      errors?: ConfigValidationIssue[];
      warnings?: ConfigValidationIssue[];
    };
    msg = j.message || msg;
    code = j.error || undefined;
    errors = Array.isArray(j.errors) ? j.errors : undefined;
    warnings = Array.isArray(j.warnings) ? j.warnings : undefined;
  } catch {}
  const err = new Error(msg) as ApiRequestError;
  err.status = res.status;
  err.code = code;
  err.errors = errors;
  err.warnings = warnings;
  return err;
}

async function apiFetch<T>(
  path: string,
  init: RequestInit = {},
  fallback = "Request failed",
): Promise<T> {
  const res = await fetch(`${API_URL}${path}`, init);
  if (res.status === 401) {
    await handleUnauthorized(res);
    throw new Error("Invalid or expired token");
  }
  if (!res.ok) throw await parseError(res, fallback);
  if (res.status === 204) return undefined as T;
  return (await res.json()) as T;
}

function authHeaders(json = false): Record<string, string> {
  return {
    ...(json ? { "Content-Type": "application/json" } : {}),
    ...getAuthHeader(),
  };
}

// --- Validation (mirrors the API rules) ---

export function validateEmail(email: string): string | null {
  const value = email.trim();
  if (!value) return "Email is required";
  if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value)) return "Enter a valid email address";
  return null;
}

export function validateUsername(username: string): string | null {
  const value = username.trim();
  if (!/^[a-z0-9._-]{3,30}$/.test(value)) {
    return "Username must be 3-30 chars: lowercase letters, numbers, . _ -";
  }
  return null;
}

export function validateProjectSlug(slug: string): string | null {
  const value = slug.trim();
  if (!value) return null;
  if (!/^[a-z0-9-]{3,40}$/.test(value)) {
    return "Slug must be 3-40 chars: lowercase letters, numbers and hyphens";
  }
  return null;
}

export function validateDescription(description: string): string | null {
  if (description.trim().length > 1000) return "Description must be 1000 characters or less";
  return null;
}

// --- Setup and auth ---

export type SetupPayload = {
  email: string;
  username: string;
  display_name: string;
  password: string;
};

/** Public: true while the instance has no users and needs its first admin. */
export async function getSetupStatus(): Promise<{ needs_setup: boolean }> {
  const res = await fetch(`${API_URL}/setup/status`, { cache: "no-store" });
  if (!res.ok) throw await parseError(res, "Failed to check setup status");
  return (await res.json()) as { needs_setup: boolean };
}

export type VersionInfo = {
  current: string;
  latest?: string;
  update_available: boolean;
  update_command?: string;
  cli_command?: string;
  release_url?: string;
  checked: boolean;
  checked_at?: string;
};

/**
 * Authenticated: the running release and, when the installer Worker is
 * reachable, the latest published one. Informational only.
 */
export async function getVersionInfo(): Promise<VersionInfo> {
  return apiFetch<VersionInfo>(
    "/system/version",
    { headers: authHeaders(), cache: "no-store" },
    "Failed to check for updates",
  );
}

/** Creates the initial administrator and returns an authenticated session. */
export async function completeSetup(
  params: SetupPayload,
): Promise<{ token: string; user: User }> {
  const res = await fetch(`${API_URL}/setup`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(params),
  });
  if (!res.ok) throw await parseError(res, "Failed to create the administrator");
  return (await res.json()) as { token: string; user: User };
}

export async function login(
  identifier: string,
  password: string,
): Promise<{ token: string; user: User }> {
  const res = await fetch(`${API_URL}/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ identifier, password }),
  });
  if (!res.ok) throw await parseError(res, "Invalid credentials");
  return (await res.json()) as { token: string; user: User };
}

export async function getMe(): Promise<User> {
  return apiFetch<User>("/auth/me", { headers: authHeaders() }, "Failed to fetch profile");
}

export async function updateMe(params: {
  username?: string;
  display_name?: string;
  /** Admins only. */
  email?: string;
}): Promise<User> {
  return apiFetch<User>(
    "/auth/me",
    {
      method: "PATCH",
      headers: authHeaders(true),
      body: JSON.stringify(params),
    },
    "Failed to update profile",
  );
}

// --- Users ---

/** Authenticated, privacy-safe search used to add project members. */
export async function searchUsers(q: string, limit = 20): Promise<User[]> {
  const params = new URLSearchParams({ q, limit: String(limit) });
  return apiFetch<User[]>(
    `/users?${params.toString()}`,
    { headers: authHeaders() },
    "Failed to search users",
  );
}

export async function getUserByUsername(username: string): Promise<User> {
  return apiFetch<User>(
    `/users/${encodeURIComponent(username)}`,
    { headers: authHeaders() },
    "Failed to fetch user",
  );
}

export async function getAdminUsers(params?: {
  q?: string;
  limit?: number;
  offset?: number;
}): Promise<User[]> {
  const query = new URLSearchParams();
  if (params?.q) query.set("q", params.q);
  query.set("limit", String(params?.limit ?? 100));
  if (params?.offset) query.set("offset", String(params.offset));
  return apiFetch<User[]>(
    `/admin/users?${query.toString()}`,
    { headers: authHeaders() },
    "Failed to fetch users",
  );
}

export type CreateUserPayload = {
  email: string;
  username: string;
  display_name: string;
  password: string;
  role: GlobalRole;
};

export async function createUser(params: CreateUserPayload): Promise<User> {
  return apiFetch<User>(
    "/admin/users",
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify(params),
    },
    "Failed to create user",
  );
}

/** Admin only: edits the email or the enabled state of an account. */
export async function updateUser(
  id: string,
  params: { email?: string; disabled?: boolean },
): Promise<User> {
  return apiFetch<User>(
    `/admin/users/${id}`,
    { method: "PATCH", headers: authHeaders(true), body: JSON.stringify(params) },
    "Failed to update user",
  );
}

export async function deleteUser(id: string): Promise<void> {
  return apiFetch<void>(
    `/admin/users/${id}`,
    { method: "DELETE", headers: authHeaders() },
    "Failed to delete user",
  );
}

// --- Projects ---

export async function getProjects(): Promise<Project[]> {
  return apiFetch<Project[]>("/projects", { headers: authHeaders() }, "Failed to fetch projects");
}

export async function getProjectById(id: string): Promise<Project> {
  return apiFetch<Project>(
    `/projects/${id}`,
    { headers: authHeaders() },
    "Failed to fetch project",
  );
}

export type CreateProjectPayload = {
  name: string;
  slug?: string;
  description: string;
};

export async function createProject(params: CreateProjectPayload): Promise<Project> {
  return apiFetch<Project>(
    "/projects",
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify(params),
    },
    "Failed to create project",
  );
}

export type UpdateProjectPayload = {
  name?: string;
  slug?: string;
  description?: string;
};

export async function updateProject(
  id: string,
  params: UpdateProjectPayload,
): Promise<Project> {
  return apiFetch<Project>(
    `/projects/${id}`,
    {
      method: "PATCH",
      headers: authHeaders(true),
      body: JSON.stringify(params),
    },
    "Failed to update project",
  );
}

export async function deleteProject(id: string): Promise<void> {
  return apiFetch<void>(
    `/projects/${id}`,
    { method: "DELETE", headers: authHeaders() },
    "Failed to delete project",
  );
}

// --- Project members ---

export async function getProjectMembers(projectId: string): Promise<Member[]> {
  return apiFetch<Member[]>(
    `/projects/${projectId}/members`,
    { headers: authHeaders() },
    "Failed to fetch members",
  );
}

export async function addProjectMember(
  projectId: string,
  userId: string,
  role: ProjectRole = "member",
): Promise<Member> {
  return apiFetch<Member>(
    `/projects/${projectId}/members`,
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify({ user_id: userId, role }),
    },
    "Failed to add member",
  );
}

export async function updateProjectMemberRole(
  projectId: string,
  userId: string,
  role: ProjectRole,
): Promise<Member> {
  return apiFetch<Member>(
    `/projects/${projectId}/members/${userId}`,
    {
      method: "PATCH",
      headers: authHeaders(true),
      body: JSON.stringify({ role }),
    },
    "Failed to update member role",
  );
}

export async function removeProjectMember(
  projectId: string,
  userId: string,
): Promise<void> {
  return apiFetch<void>(
    `/projects/${projectId}/members/${userId}`,
    { method: "DELETE", headers: authHeaders() },
    "Failed to remove member",
  );
}

// --- Stats (admin) ---

export async function getStatsOverview(): Promise<StatsOverview> {
  return apiFetch<StatsOverview>(
    "/admin/stats/overview",
    { headers: authHeaders() },
    "Failed to fetch host stats",
  );
}

export async function getStatsHistory(params: {
  days: number;
  tz?: string;
}): Promise<StatsHistory> {
  const query = new URLSearchParams({ days: String(params.days) });
  if (params.tz) query.set("tz", params.tz);
  return apiFetch<StatsHistory>(
    `/admin/stats/history?${query.toString()}`,
    { headers: authHeaders() },
    "Failed to fetch host history",
  );
}

export async function getStatsMetrics(): Promise<StatsMetrics> {
  return apiFetch<StatsMetrics>(
    "/admin/stats/metrics",
    { headers: authHeaders() },
    "Failed to fetch runtime metrics",
  );
}

// --- Domains (admin) ---

export type DomainRouteKind = "main" | "service";

export type DomainRoute = {
  id: string;
  domain_id: string;
  hostname: string;
  kind: DomainRouteKind;
  target: string;
  dns_record_id: string;
  created_at: string;
};

export type LinkedDomain = {
  id: string;
  account_id: string;
  zone_id: string;
  name: string;
  created_at: string;
  routes: DomainRoute[];
};

export type DomainConnector = {
  running: boolean;
  started_at?: string;
  error?: string;
};

export type CloudflareAccount = {
  id: string;
  cf_account_id: string;
  name: string;
  tunnel_id?: string;
  tunnel_name?: string;
  created_at: string;
  updated_at: string;
  domains: LinkedDomain[];
  connector: DomainConnector;
};

export type LinkDomainPayload = {
  domain: string;
  subdomain?: string;
  api_token?: string;
};

export type LinkDomainResult = {
  account: CloudflareAccount;
  domain: LinkedDomain;
  warnings: string[] | null;
};

export type DomainUsageTotals = {
  requests: number;
  bytes: number;
  visits: number;
};

export type DomainUsagePoint = DomainUsageTotals & {
  day: string;
};

export type DomainRouteUsage = DomainUsageTotals & {
  domain_id: string;
  domain_name: string;
  hostname: string;
  kind: DomainRouteKind;
};

export type DomainUsage = {
  days: number;
  generated_at: string;
  totals: DomainUsageTotals;
  series: DomainUsagePoint[];
  routes: DomainRouteUsage[];
  warnings: string[] | null;
};

export async function getDomains(): Promise<CloudflareAccount[]> {
  return apiFetch<CloudflareAccount[]>(
    "/admin/domains",
    { headers: authHeaders() },
    "Failed to fetch domains",
  );
}

export async function linkDomain(params: LinkDomainPayload): Promise<LinkDomainResult> {
  return apiFetch<LinkDomainResult>(
    "/admin/domains",
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify(params),
    },
    "Failed to link domain",
  );
}

export async function syncDomain(id: string): Promise<LinkDomainResult> {
  return apiFetch<LinkDomainResult>(
    `/admin/domains/${id}/sync`,
    { method: "POST", headers: authHeaders() },
    "Failed to sync domain",
  );
}

export type EmailDomainRecord = {
  record: string;
  name: string;
  type: string;
  value: string;
  ttl: string;
  status: string;
  priority?: number;
};

export type EmailSettings = {
  enabled: boolean;
  api_key_set: boolean;
  from_address: string;
  from_name: string;
  domain_id?: string;
  domain_name: string;
  domain_status: string;
  records: EmailDomainRecord[];
  last_error: string;
  last_checked_at?: string;
  updated_at: string;
};

export type EmailDomainSetupResult = {
  settings: EmailSettings;
  dns: { name: string; type: string; action: string; record_id: string }[];
};

export async function getEmailSettings(): Promise<EmailSettings> {
  return apiFetch<EmailSettings>(
    "/admin/email",
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load email settings",
  );
}

export async function saveEmailSettings(params: {
  enabled: boolean;
  api_key?: string;
  from_address: string;
  from_name: string;
}): Promise<EmailSettings> {
  return apiFetch<EmailSettings>(
    "/admin/email",
    { method: "PUT", headers: authHeaders(true), body: JSON.stringify(params) },
    "Failed to save email settings",
  );
}

export async function setupEmailDomain(domain: string): Promise<EmailDomainSetupResult> {
  return apiFetch<EmailDomainSetupResult>(
    "/admin/email/domain",
    { method: "POST", headers: authHeaders(true), body: JSON.stringify({ domain }) },
    "Failed to set up the sending domain",
  );
}

export async function verifyEmailDomain(): Promise<EmailSettings> {
  return apiFetch<EmailSettings>(
    "/admin/email/domain/verify",
    { method: "POST", headers: authHeaders() },
    "Failed to verify the sending domain",
  );
}

export async function sendTestEmail(to?: string): Promise<void> {
  return apiFetch<void>(
    "/admin/email/test",
    { method: "POST", headers: authHeaders(true), body: JSON.stringify({ to: to ?? "" }) },
    "Failed to send the test email",
  );
}

export async function unlinkDomain(id: string): Promise<void> {
  return apiFetch<void>(
    `/admin/domains/${id}`,
    { method: "DELETE", headers: authHeaders() },
    "Failed to unlink domain",
  );
}

export async function getDomainUsage(days: number): Promise<DomainUsage> {
  return apiFetch<DomainUsage>(
    `/admin/domains/usage?days=${days}`,
    { headers: authHeaders() },
    "Failed to fetch domain usage",
  );
}

// --- Project analytics ---

export type ProjectAnalyticsTotals = {
  requests: number;
  bytes: number;
  visits: number;
  errors_4xx: number;
  errors_5xx: number;
};

export type ProjectAnalyticsPoint = {
  time: string;
  requests: number;
  bytes: number;
  visits: number;
};

export type ProjectAnalyticsBreakdown = {
  name: string;
  requests: number;
  bytes: number;
  visits: number;
};

export type ProjectAnalyticsStatus = {
  status: number;
  requests: number;
  bytes: number;
  visits: number;
};

export type ProjectAnalytics = {
  days: number;
  generated_at: string;
  totals: ProjectAnalyticsTotals;
  series: ProjectAnalyticsPoint[];
  hosts: ProjectAnalyticsBreakdown[];
  top_paths: ProjectAnalyticsBreakdown[];
  statuses: ProjectAnalyticsStatus[];
  countries: ProjectAnalyticsBreakdown[];
  devices: ProjectAnalyticsBreakdown[];
  browsers: ProjectAnalyticsBreakdown[];
  operating_systems: ProjectAnalyticsBreakdown[];
  cache: ProjectAnalyticsBreakdown[];
  warnings: string[] | null;
};

export type ProjectRequestEntry = {
  time: string;
  host: string;
  method: string;
  path: string;
  query: string;
  status: number;
  ip: string;
  country: string;
  user_agent: string;
  browser: string;
  os: string;
  device: string;
  cache_status: string;
  duration_ms: number;
};

export type ProjectRequests = {
  days: number;
  generated_at: string;
  requests: ProjectRequestEntry[];
  warnings: string[] | null;
  sampled: boolean;
};

export type ProjectRequestQuery = {
  days: number;
  limit?: number;
  host?: string;
  method?: string;
  status?: string;
  path?: string;
  before?: string;
};

export async function getProjectAnalytics(projectId: string, days: number): Promise<ProjectAnalytics> {
  return apiFetch<ProjectAnalytics>(
    `/projects/${projectId}/analytics?days=${days}`,
    { headers: authHeaders() },
    "Failed to fetch project analytics",
  );
}

export async function getProjectRequests(
  projectId: string,
  params: ProjectRequestQuery,
): Promise<ProjectRequests> {
  const query = new URLSearchParams({ days: String(params.days) });
  if (params.limit) query.set("limit", String(params.limit));
  if (params.host) query.set("host", params.host);
  if (params.method) query.set("method", params.method);
  if (params.status) query.set("status", params.status);
  if (params.path) query.set("path", params.path);
  if (params.before) query.set("before", params.before);
  return apiFetch<ProjectRequests>(
    `/projects/${projectId}/requests?${query.toString()}`,
    { headers: authHeaders() },
    "Failed to fetch project requests",
  );
}

// --- GitHub ---

export type GitHubDomainOption = {
  id: string;
  name: string;
  hostname: string;
};

export type GitHubApp = {
  app_id: number;
  slug: string;
  name: string;
  owner_login: string;
  owner_type: "User" | "Organization";
  domain_id: string;
  public_url: string;
  client_id: string;
  permissions?: Record<string, string>;
  events?: string[];
  webhook_verified_at?: string;
  created_at: string;
  updated_at: string;
};

export type GitHubInstallation = {
  installation_id: number;
  account_github_id: number;
  account_login: string;
  account_type: "User" | "Organization";
  repository_selection: string;
  suspended_at?: string;
  deleted_at?: string;
  created_at: string;
  updated_at: string;
};

export type GitHubUser = {
  user_id: string;
  github_user_id: number;
  login: string;
  avatar_url: string;
  created_at: string;
  updated_at: string;
};

export type GitHubLinkedAccount = {
  login: string;
  type: "User" | "Organization";
};

export type GitHubProfileStatus = {
  app_configured: boolean;
  connected: boolean;
  user?: GitHubUser;
  accounts: GitHubLinkedAccount[];
  installations: GitHubInstallation[];
};

export type GitHubRepoConfigStatus = "ready" | "missing_config" | "invalid_config";

export type GitHubRepo = {
  repo_id: number;
  full_name: string;
  private: boolean;
  default_branch: string;
  config_status: GitHubRepoConfigStatus;
  config?: Record<string, unknown>;
};

export type GitHubReposResponse = {
  repositories: GitHubRepo[];
  can_write_contents: boolean;
};

export type DatabaseEngine = "postgres" | "mysql" | "mariadb" | "mongodb" | "valkey" | "redis";

export type ComposeResources = {
  cpu?: number;
  memory?: string;
  storage?: string;
};

export type ComposeVolumeSuggestion = {
  name: string;
  size: string;
  backup: boolean;
};

export type ComposeServicePreview = {
  name: string;
  source: string;
  type: "app" | "database" | "skip";
  engine: DatabaseEngine | "";
  ports: number[];
  resources?: ComposeResources | null;
  volumes: ComposeVolumeSuggestion[];
  warnings: string[];
};

export type ComposePreview = {
  repo: string;
  branch: string;
  compose_file: string;
  services: ComposeServicePreview[];
  zones: string[];
  warnings: string[];
};

export type ConfigValidationResult = {
  valid: boolean;
  errors: ConfigValidationIssue[];
  warnings: ConfigValidationIssue[];
};

export type ConfigCommitResult = {
  source: ProjectSource;
  commit_sha: string;
};

export type ProjectConfigPayload = {
  installation_id: number;
  repo: string;
  branch: string;
  config: Record<string, unknown>;
};

export type GitHubBranch = {
  name: string;
  protected: boolean;
};

export type ProjectSourceStatus =
  | "active"
  | "suspended_install"
  | "repo_removed"
  | "branch_gone"
  | "needs_reconnect";

export type ProjectSource = {
  project_id: string;
  project_name?: string;
  installation_id: number;
  github_repo_id: number;
  repo: string;
  branch: string;
  status: ProjectSourceStatus;
  config?: Record<string, unknown>;
  config_sha?: string;
  created_by: string | null;
  last_checked_at?: string;
  created_at: string;
  updated_at: string;
};

export type GitHubAdminStatus = {
  domain_available: boolean;
  app_configured: boolean;
  app?: GitHubApp;
  installations_count: number;
  sources_count: number;
  warnings: string[];
};

export type GitHubAdminOverview = {
  status: GitHubAdminStatus;
  domains: GitHubDomainOption[];
  installations: GitHubInstallation[];
  sources: ProjectSource[];
};

export type GitHubManifestResponse = {
  action_url: string;
  manifest: string;
  state: string;
};

export async function getProfileGitHub(): Promise<GitHubProfileStatus> {
  return apiFetch<GitHubProfileStatus>(
    "/profile/github",
    { headers: authHeaders() },
    "Failed to load GitHub account",
  );
}

export async function getGitHubConnectURL(): Promise<string> {
  const res = await apiFetch<{ url: string }>(
    "/profile/github/connect-url",
    { headers: authHeaders() },
    "Failed to start GitHub connection",
  );
  return res.url;
}

export async function getAdminGitHub(): Promise<GitHubAdminOverview> {
  return apiFetch<GitHubAdminOverview>(
    "/admin/github",
    { headers: authHeaders() },
    "Failed to load GitHub settings",
  );
}

export async function createGitHubManifest(params: {
  domain_id: string;
  owner_type: "User" | "Organization";
  owner_login?: string;
  app_name?: string;
  public?: boolean;
}): Promise<GitHubManifestResponse> {
  return apiFetch<GitHubManifestResponse>(
    "/admin/github/manifest",
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify(params),
    },
    "Failed to start GitHub App creation",
  );
}

export async function syncGitHub(): Promise<GitHubAdminOverview> {
  return apiFetch<GitHubAdminOverview>(
    "/admin/github/sync",
    { method: "POST", headers: authHeaders() },
    "Failed to sync GitHub installations",
  );
}

export async function deleteGitHubApp(): Promise<void> {
  return apiFetch<void>(
    "/admin/github",
    { method: "DELETE", headers: authHeaders() },
    "Failed to remove the GitHub App",
  );
}

export async function getProjectSource(
  projectId: string,
): Promise<{ source: ProjectSource | null }> {
  return apiFetch<{ source: ProjectSource | null }>(
    `/projects/${projectId}/source`,
    { headers: authHeaders() },
    "Failed to load project source",
  );
}

export async function getProjectSourceRepos(
  projectId: string,
  installationId: number,
): Promise<GitHubReposResponse> {
  return apiFetch<GitHubReposResponse>(
    `/projects/${projectId}/source/repos?installation_id=${installationId}`,
    { headers: authHeaders() },
    "Failed to load repositories",
  );
}

export async function getProjectSourceComposePreview(
  projectId: string,
  params: { installation_id: number; repo: string; branch: string },
): Promise<ComposePreview> {
  const query = new URLSearchParams({
    installation_id: String(params.installation_id),
    repo: params.repo,
    branch: params.branch,
  });
  return apiFetch<ComposePreview>(
    `/projects/${projectId}/source/compose-preview?${query.toString()}`,
    { headers: authHeaders() },
    "Failed to inspect the Compose file",
  );
}

export async function validateProjectConfig(
  projectId: string,
  params: ProjectConfigPayload,
): Promise<ConfigValidationResult> {
  return apiFetch<ConfigValidationResult>(
    `/projects/${projectId}/source/config/validate`,
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify(params),
    },
    "Failed to validate tinycloud.json",
  );
}

export async function commitProjectConfig(
  projectId: string,
  params: ProjectConfigPayload,
): Promise<ConfigCommitResult> {
  return apiFetch<ConfigCommitResult>(
    `/projects/${projectId}/source/config/commit`,
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify(params),
    },
    "Failed to commit tinycloud.json",
  );
}

export async function getProjectSourceBranches(
  projectId: string,
  installationId: number,
  repo: string,
): Promise<GitHubBranch[]> {
  const query = new URLSearchParams({
    installation_id: String(installationId),
    repo,
  });
  const res = await apiFetch<{ branches: GitHubBranch[] }>(
    `/projects/${projectId}/source/branches?${query.toString()}`,
    { headers: authHeaders() },
    "Failed to load branches",
  );
  return res.branches;
}

export async function linkProjectSource(
  projectId: string,
  params: { installation_id: number; repo: string; branch: string },
): Promise<ProjectSource> {
  return apiFetch<ProjectSource>(
    `/projects/${projectId}/source`,
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify(params),
    },
    "Failed to link repository",
  );
}

export async function unlinkProjectSource(projectId: string): Promise<void> {
  return apiFetch<void>(
    `/projects/${projectId}/source`,
    { method: "DELETE", headers: authHeaders() },
    "Failed to unlink repository",
  );
}

export type ProjectChecks = {
  available: boolean;
  checks: unknown[];
  message: string;
};

export async function getProjectChecks(projectId: string): Promise<ProjectChecks> {
  return apiFetch<ProjectChecks>(
    `/projects/${projectId}/checks`,
    { headers: authHeaders() },
    "Failed to load checks",
  );
}

export async function requestProjectCheck(projectId: string): Promise<void> {
  return apiFetch<void>(
    `/projects/${projectId}/source/check`,
    { method: "POST", headers: authHeaders() },
    "Checks are not implemented yet",
  );
}

// --- Deployments ---

export type DeploymentStatus =
  | "queued"
  | "running"
  | "awaiting_confirmation"
  | "succeeded"
  | "failed"
  | "cancelled";

export type DeploymentPhase =
  | "queued"
  | "fetch"
  | "validate"
  | "plan"
  | "build"
  | "apply"
  | "verify"
  | "routes"
  | "finalize"
  | "rollback";

export type DeploymentChangeSeverity = "safe" | "confirm" | "blocked";

export type DeploymentChange = {
  severity: DeploymentChangeSeverity;
  code: string;
  path: string;
  message: string;
  from?: string;
  to?: string;
};

export type DeploymentChangePlan = {
  baseline_id?: string;
  baseline_sha?: string;
  changes: DeploymentChange[];
  change_counts: { safe: number; confirm: number; blocked: number };
  blocked: boolean;
  requires_confirmation: boolean;
  notes?: string[];
};

export type DeploymentRoute = {
  hostname: string;
  service: string;
  port: number;
};

export type Deployment = {
  id: string;
  project_id: string;
  project_slug: string;
  project_name: string;
  repo_full_name: string;
  branch: string;
  commit_sha: string;
  commit_message: string;
  trigger: string;
  status: DeploymentStatus;
  phase: DeploymentPhase;
  base_deployment_id?: string;
  rollback_of?: string;
  config?: unknown;
  compose?: unknown;
  compose_digest?: string;
  change_plan?: DeploymentChangePlan | null;
  confirmed_by?: string;
  confirmed_at?: string;
  image_digests?: Record<string, string>;
  env_revision?: string;
  routes?: DeploymentRoute[];
  requested_by?: string;
  cancel_requested: boolean;
  error?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
  /** Present only while the deployment is awaiting confirmation. */
  confirmation_token?: string;
};

export type ProjectDeployments = {
  deployments: Deployment[];
  current?: Deployment;
  deployer_online: boolean;
};

export type ProjectEnvVar = {
  name: string;
  revision: string;
  updated_by?: string;
  updated_at: string;
};

export type ProjectEnv = {
  variables: ProjectEnvVar[];
  /** True when a variable changed after the live deployment took its snapshot. */
  pending_redeploy: boolean;
  deployer_online: boolean;
};

export async function getProjectDeployments(
  projectId: string,
  limit = 10,
): Promise<ProjectDeployments> {
  return apiFetch<ProjectDeployments>(
    `/projects/${projectId}/deployments?limit=${limit}`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load deployments",
  );
}

export async function createProjectDeployment(projectId: string): Promise<Deployment> {
  return apiFetch<Deployment>(
    `/projects/${projectId}/deployments`,
    { method: "POST", headers: authHeaders(), cache: "no-store" },
    "Failed to queue deployment",
  );
}

export async function getDeployment(deploymentId: string): Promise<Deployment> {
  return apiFetch<Deployment>(
    `/deployments/${deploymentId}`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load deployment",
  );
}

export async function cancelDeployment(deploymentId: string): Promise<Deployment> {
  return apiFetch<Deployment>(
    `/deployments/${deploymentId}/cancel`,
    { method: "POST", headers: authHeaders() },
    "Failed to cancel deployment",
  );
}

export async function confirmDeployment(
  deploymentId: string,
  token?: string,
): Promise<Deployment> {
  return apiFetch<Deployment>(
    `/deployments/${deploymentId}/confirm`,
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify({ token: token ?? "" }),
    },
    "Failed to confirm deployment",
  );
}

export async function rollbackDeployment(deploymentId: string): Promise<Deployment> {
  return apiFetch<Deployment>(
    `/deployments/${deploymentId}/rollback`,
    { method: "POST", headers: authHeaders() },
    "Failed to queue rollback",
  );
}

export async function getProjectEnv(projectId: string): Promise<ProjectEnv> {
  return apiFetch<ProjectEnv>(
    `/projects/${projectId}/env`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load environment variables",
  );
}

export async function setProjectEnv(
  projectId: string,
  name: string,
  value: string,
): Promise<ProjectEnvVar> {
  return apiFetch<ProjectEnvVar>(
    `/projects/${projectId}/env/${encodeURIComponent(name)}`,
    {
      method: "PUT",
      headers: authHeaders(true),
      body: JSON.stringify({ value }),
    },
    "Failed to save environment variable",
  );
}

export async function deleteProjectEnv(projectId: string, name: string): Promise<void> {
  return apiFetch<void>(
    `/projects/${projectId}/env/${encodeURIComponent(name)}`,
    { method: "DELETE", headers: authHeaders() },
    "Failed to delete environment variable",
  );
}

export async function revealProjectEnv(
  projectId: string,
  name: string,
): Promise<{ name: string; value: string }> {
  return apiFetch<{ name: string; value: string }>(
    `/projects/${projectId}/env/${encodeURIComponent(name)}`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to reveal environment variable",
  );
}

export async function bulkSetProjectEnv(
  projectId: string,
  variables: { name: string; value: string }[],
): Promise<{ variables: ProjectEnvVar[] }> {
  return apiFetch<{ variables: ProjectEnvVar[] }>(
    `/projects/${projectId}/env/bulk`,
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify({ variables }),
    },
    "Failed to save environment variables",
  );
}

// --- Overview, runtime control and instances ---

export type DerivedStatus =
  | "healthy"
  | "starting"
  | "degraded"
  | "deploying"
  | "needs_confirmation"
  | "failed"
  | "paused"
  | "no_deployments"
  | "unknown";

export type ServiceHealth = "healthy" | "starting" | "unhealthy" | "failed" | "stopped";

export type ServiceState = {
  name: string;
  state: ServiceHealth;
};

/** A deployment without its large config and compose payloads. */
export type DeploymentBrief = {
  id: string;
  project_id: string;
  project_name?: string;
  project_slug?: string;
  repo_full_name: string;
  status: DeploymentStatus;
  trigger: string;
  branch: string;
  commit_sha: string;
  commit_message: string;
  error?: string;
  env_revision?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
};

export type ProjectCardData = Project & {
  status: DerivedStatus;
  services: ServiceState[];
  last_deployment: DeploymentBrief | null;
};

export type HomeOverview = {
  counts: {
    projects: number;
    services: number;
    healthy: number;
    deploying: number;
    paused: number;
    failed_24h: number;
  };
  deploying: string[];
  failed: string[];
  projects: ProjectCardData[];
  recent_deployments: DeploymentBrief[];
  deployer_online: boolean;
};

export type RuntimeAction = "pause" | "resume" | "restart" | "teardown";
export type RuntimeCommandStatus = "queued" | "running" | "succeeded" | "failed" | "cancelled";

export type RuntimeCommand = {
  id: string;
  project_id: string;
  action: RuntimeAction;
  status: RuntimeCommandStatus;
  attempts: number;
  max_attempts: number;
  error?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
};

export type ProjectInstance = {
  sampled_at: string;
  container_id: string;
  container_name: string;
  service: string;
  deployment_id?: string;
  cpu_pct: number;
  mem_used_bytes: number;
  mem_limit_bytes: number;
  net_rx_bytes: number;
  net_tx_bytes: number;
  pids: number;
  status: string;
  health: string;
  restart_count: number;
};

export type ProjectDomain = {
  id: string;
  hostname: string;
  kind: DomainRouteKind;
  service?: string;
  state?: string;
};

export type ProjectOverview = {
  project: Project;
  status: DerivedStatus;
  services: ServiceState[];
  source: ProjectSource | null;
  domains: ProjectDomain[];
  instances: ProjectInstance[];
  usage: {
    cpu_pct: number;
    mem_used_bytes: number;
    mem_limit_bytes: number;
    instances: number;
    running: number;
  };
  current_deployment: DeploymentBrief | null;
  last_deployment: DeploymentBrief | null;
  command: RuntimeCommand | null;
  env: { count: number; pending_redeploy: boolean };
  database: DatabaseInfo;
  deployer_online: boolean;
};

// --- Database Studio ---

export type DatabaseService = {
  name: string;
  engine: "postgres";
  state: string;
  running: boolean;
};

export type DatabaseInfo = {
  available: boolean;
  paused: boolean;
  can_write: boolean;
  services: DatabaseService[];
};

export type DatabaseColumn = {
  name: string;
  type: string;
  nullable: boolean;
  default: string | null;
  identity: boolean;
  primary: boolean;
  unique: boolean;
};

export type DatabaseTable = {
  schema: string;
  name: string;
  kind: "table" | "partitioned_table";
  comment: string;
  columns: DatabaseColumn[];
};

export type DatabaseRelationship = {
  name: string;
  source_schema: string;
  source_table: string;
  source_column: string;
  target_schema: string;
  target_table: string;
  target_column: string;
};

export type DatabaseSchema = {
  schemas: string[];
  tables: DatabaseTable[];
  relationships: DatabaseRelationship[];
};

export type DatabaseQueryResult = {
  columns: string[];
  rows: (string | null)[][];
  row_count: number;
  command?: string;
  truncated?: boolean;
  duration_ms?: number;
};

export type DatabaseJobStatus = "queued" | "running" | "succeeded" | "failed";

export type DatabaseJob<T = unknown> = {
  id: string;
  project_id: string;
  service: string;
  kind: "json" | "sql";
  status: DatabaseJobStatus;
  attempts: number;
  error?: string;
  result?: T;
  duration_ms: number;
  created_at: string;
  started_at?: string;
  finished_at?: string;
};

export type SavedDatabaseQuery = {
  id: string;
  project_id: string;
  name: string;
  sql: string;
  created_by?: string;
  created_at: string;
  updated_at: string;
};

export type TableRow = Record<string, unknown>;

function databaseQuery(service?: string): string {
  return service ? `?service=${encodeURIComponent(service)}` : "";
}

export async function getDatabaseInfo(projectId: string): Promise<DatabaseInfo> {
  return apiFetch<DatabaseInfo>(
    `/projects/${projectId}/database`,
    { headers: authHeaders() },
    "Failed to load database info",
  );
}

export async function getDatabaseSchema(projectId: string, service?: string): Promise<DatabaseJob<DatabaseSchema>> {
  return apiFetch<DatabaseJob<DatabaseSchema>>(
    `/projects/${projectId}/database/schema${databaseQuery(service)}`,
    { headers: authHeaders() },
    "Failed to load the database schema",
  );
}

export async function runDatabaseQuery(
  projectId: string,
  sql: string,
  service?: string,
): Promise<DatabaseJob<DatabaseQueryResult>> {
  return apiFetch<DatabaseJob<DatabaseQueryResult>>(
    `/projects/${projectId}/database/query`,
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify({ sql, service }),
    },
    "Failed to run the query",
  );
}

export async function getDatabaseJob<T = unknown>(
  projectId: string,
  jobId: string,
): Promise<DatabaseJob<T>> {
  return apiFetch<DatabaseJob<T>>(
    `/projects/${projectId}/database/jobs/${jobId}`,
    { headers: authHeaders() },
    "Failed to load the query result",
  );
}

export type DatabaseRowsParams = {
  service?: string;
  order?: string;
  direction?: "asc" | "desc";
  column?: string;
  value?: string;
  limit?: number;
  offset?: number;
};

export async function getDatabaseRows(
  projectId: string,
  schema: string,
  table: string,
  params: DatabaseRowsParams = {},
): Promise<DatabaseJob<TableRow[]>> {
  const query = new URLSearchParams();
  if (params.service) query.set("service", params.service);
  if (params.order) query.set("order", params.order);
  if (params.direction) query.set("direction", params.direction);
  if (params.column) query.set("column", params.column);
  if (params.value) query.set("value", params.value);
  query.set("limit", String(params.limit ?? 100));
  query.set("offset", String(params.offset ?? 0));
  return apiFetch<DatabaseJob<TableRow[]>>(
    `/projects/${projectId}/database/tables/${encodeURIComponent(schema)}/${encodeURIComponent(table)}/rows?${query.toString()}`,
    { headers: authHeaders() },
    "Failed to load table rows",
  );
}

export async function insertDatabaseRow(
  projectId: string,
  schema: string,
  table: string,
  values: Record<string, unknown>,
  service?: string,
): Promise<DatabaseJob<TableRow[]>> {
  return apiFetch<DatabaseJob<TableRow[]>>(
    `/projects/${projectId}/database/tables/${encodeURIComponent(schema)}/${encodeURIComponent(table)}/rows`,
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify({ service, values }),
    },
    "Failed to insert the row",
  );
}

export async function updateDatabaseRow(
  projectId: string,
  schema: string,
  table: string,
  values: Record<string, unknown>,
  where: Record<string, unknown>,
  service?: string,
): Promise<DatabaseJob<TableRow[]>> {
  return apiFetch<DatabaseJob<TableRow[]>>(
    `/projects/${projectId}/database/tables/${encodeURIComponent(schema)}/${encodeURIComponent(table)}/rows`,
    {
      method: "PATCH",
      headers: authHeaders(true),
      body: JSON.stringify({ service, values, where }),
    },
    "Failed to update the row",
  );
}

export async function deleteDatabaseRow(
  projectId: string,
  schema: string,
  table: string,
  where: Record<string, unknown>,
  service?: string,
): Promise<DatabaseJob<TableRow[]>> {
  return apiFetch<DatabaseJob<TableRow[]>>(
    `/projects/${projectId}/database/tables/${encodeURIComponent(schema)}/${encodeURIComponent(table)}/rows`,
    {
      method: "DELETE",
      headers: authHeaders(true),
      body: JSON.stringify({ service, where }),
    },
    "Failed to delete the row",
  );
}

export async function listSavedDatabaseQueries(projectId: string): Promise<SavedDatabaseQuery[]> {
  return apiFetch<SavedDatabaseQuery[]>(
    `/projects/${projectId}/database/saved-queries`,
    { headers: authHeaders() },
    "Failed to load saved queries",
  );
}

export async function createSavedDatabaseQuery(
  projectId: string,
  name: string,
  sql: string,
): Promise<SavedDatabaseQuery> {
  return apiFetch<SavedDatabaseQuery>(
    `/projects/${projectId}/database/saved-queries`,
    {
      method: "POST",
      headers: authHeaders(true),
      body: JSON.stringify({ name, sql }),
    },
    "Failed to save the query",
  );
}

export async function updateSavedDatabaseQuery(
  projectId: string,
  queryId: string,
  name: string,
  sql: string,
): Promise<SavedDatabaseQuery> {
  return apiFetch<SavedDatabaseQuery>(
    `/projects/${projectId}/database/saved-queries/${queryId}`,
    {
      method: "PATCH",
      headers: authHeaders(true),
      body: JSON.stringify({ name, sql }),
    },
    "Failed to update the saved query",
  );
}

export async function deleteSavedDatabaseQuery(projectId: string, queryId: string): Promise<void> {
  return apiFetch<void>(
    `/projects/${projectId}/database/saved-queries/${queryId}`,
    { method: "DELETE", headers: authHeaders() },
    "Failed to delete the saved query",
  );
}

export type ProjectVolumeSample = {
  sampled_at: string;
  bytes: number;
  volumes: number;
};

export type ProjectStats = {
  project_id: string;
  hours: number;
  deployer_online: boolean;
  history: ProjectInstance[];
  volumes: ProjectVolumeSample[];
};

export type DeploymentEvent = {
  id: number;
  deployment_id: string;
  level: string;
  phase: string;
  message: string;
  created_at: string;
};

export type DeploymentLog = {
  id: number;
  deployment_id: string;
  stream: string;
  message: string;
  created_at: string;
};

export type ProjectLog = {
  id: number;
  project_id: string;
  deployment_id?: string;
  container_id: string;
  container_name: string;
  service: string;
  message: string;
  logged_at: string;
};

export async function getHomeOverview(): Promise<HomeOverview> {
  return apiFetch<HomeOverview>(
    "/overview",
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load overview",
  );
}

export async function getProjectOverview(projectId: string): Promise<ProjectOverview> {
  return apiFetch<ProjectOverview>(
    `/projects/${projectId}/overview`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load project",
  );
}

export async function getProjectStats(projectId: string, hours: number): Promise<ProjectStats> {
  return apiFetch<ProjectStats>(
    `/projects/${projectId}/stats?hours=${hours}`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load project stats",
  );
}

export async function runProjectCommand(
  projectId: string,
  action: "pause" | "resume" | "restart",
): Promise<{ project_id: string; runtime_state: RuntimeState; command: RuntimeCommand }> {
  return apiFetch(
    `/projects/${projectId}/${action}`,
    { method: "POST", headers: authHeaders(), cache: "no-store" },
    `Failed to ${action} project`,
  );
}

export async function listAllDeployments(params?: {
  limit?: number;
  status?: DeploymentStatus;
  before?: string;
}): Promise<DeploymentBrief[]> {
  const query = new URLSearchParams();
  if (params?.limit) query.set("limit", String(params.limit));
  if (params?.status) query.set("status", params.status);
  if (params?.before) query.set("before", params.before);
  const suffix = query.toString() ? `?${query.toString()}` : "";
  const data = await apiFetch<{ deployments: DeploymentBrief[] }>(
    `/deployments${suffix}`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load deployments",
  );
  return data.deployments;
}

export async function getDeploymentInstances(deploymentId: string): Promise<ProjectInstance[]> {
  const data = await apiFetch<{ instances: ProjectInstance[] }>(
    `/deployments/${deploymentId}/instances`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load instances",
  );
  return data.instances;
}

/**
 * Streams deployment events over SSE. EventSource cannot send an
 * Authorization header, so this reads the stream with fetch. The promise
 * resolves when the server reports the deployment is done.
 */
export async function streamDeploymentEvents(
  deploymentId: string,
  after: number,
  onEvent: (event: DeploymentEvent) => void,
  signal: AbortSignal,
): Promise<"done" | "closed"> {
  const res = await fetch(`${API_URL}/deployments/${deploymentId}/events?after=${after}`, {
    headers: { ...authHeaders(), Accept: "text/event-stream" },
    cache: "no-store",
    signal,
  });
  if (res.status === 401) {
    await handleUnauthorized(res);
    throw new Error("Invalid or expired token");
  }
  if (!res.ok) throw await parseError(res, "Failed to load deployment events");

  const contentType = res.headers.get("content-type") ?? "";
  if (!contentType.includes("text/event-stream")) {
    const data = (await res.json()) as { events?: DeploymentEvent[] };
    for (const event of data.events ?? []) onEvent(event);
    return "closed";
  }
  if (!res.body) return "closed";

  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) return "closed";
    buffer += decoder.decode(value, { stream: true });
    let boundary = buffer.indexOf("\n\n");
    while (boundary !== -1) {
      const frame = buffer.slice(0, boundary);
      buffer = buffer.slice(boundary + 2);
      let eventName = "message";
      const dataLines: string[] = [];
      for (const line of frame.split("\n")) {
        if (line.startsWith("event:")) eventName = line.slice(6).trim();
        else if (line.startsWith("data:")) dataLines.push(line.slice(5).trim());
      }
      if (eventName === "done") return "done";
      if (dataLines.length > 0) {
        try {
          onEvent(JSON.parse(dataLines.join("\n")) as DeploymentEvent);
        } catch {}
      }
      boundary = buffer.indexOf("\n\n");
    }
  }
}

async function readLogStream<T>(
  res: Response,
  onLog: (entry: T) => void,
  onOpen?: () => void,
): Promise<"done" | "closed"> {
  if (!res.body) return "closed";
  onOpen?.();
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) return "closed";
    buffer += decoder.decode(value, { stream: true });
    let boundary = buffer.indexOf("\n\n");
    while (boundary !== -1) {
      const frame = buffer.slice(0, boundary);
      buffer = buffer.slice(boundary + 2);
      let eventName = "message";
      const dataLines: string[] = [];
      for (const line of frame.split("\n")) {
        if (line.startsWith("event:")) eventName = line.slice(6).trim();
        else if (line.startsWith("data:")) dataLines.push(line.slice(5).trim());
      }
      if (eventName === "done") return "done";
      if (dataLines.length > 0) {
        try {
          onLog(JSON.parse(dataLines.join("\n")) as T);
        } catch {}
      }
      boundary = buffer.indexOf("\n\n");
    }
  }
}

function logQuery(containerId: string, after: number, limit: number): string {
  const query = new URLSearchParams({ after: String(after), limit: String(limit) });
  if (containerId) query.set("container_id", containerId);
  return query.toString();
}

export async function getDeploymentLogs(
  deploymentId: string,
  after = 0,
  limit = 500,
): Promise<DeploymentLog[]> {
  const data = await apiFetch<{ logs: DeploymentLog[] }>(
    `/deployments/${deploymentId}/build-logs?${logQuery("", after, limit)}`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load build logs",
  );
  return data.logs;
}

export async function streamDeploymentLogs(
  deploymentId: string,
  after: number,
  onLog: (entry: DeploymentLog) => void,
  signal: AbortSignal,
  onOpen?: () => void,
): Promise<"done" | "closed"> {
  const res = await fetch(`${API_URL}/deployments/${deploymentId}/build-logs?after=${after}`, {
    headers: { ...authHeaders(), Accept: "text/event-stream" },
    cache: "no-store",
    signal,
  });
  if (res.status === 401) {
    await handleUnauthorized(res);
    throw new Error("Invalid or expired token");
  }
  if (!res.ok) throw await parseError(res, "Failed to load build logs");

  const contentType = res.headers.get("content-type") ?? "";
  if (!contentType.includes("text/event-stream")) {
    const data = (await res.json()) as { logs?: DeploymentLog[] };
    onOpen?.();
    for (const entry of data.logs ?? []) onLog(entry);
    return "closed";
  }
  return readLogStream(res, onLog, onOpen);
}

export async function getProjectLogs(
  projectId: string,
  containerId = "",
  after = 0,
  limit = 300,
): Promise<ProjectLog[]> {
  const data = await apiFetch<{ logs: ProjectLog[] }>(
    `/projects/${projectId}/logs?${logQuery(containerId, after, limit)}`,
    { headers: authHeaders(), cache: "no-store" },
    "Failed to load project logs",
  );
  return data.logs;
}

export async function streamProjectLogs(
  projectId: string,
  containerId: string,
  after: number,
  onLog: (entry: ProjectLog) => void,
  signal: AbortSignal,
  onOpen?: () => void,
): Promise<"done" | "closed"> {
  const res = await fetch(
    `${API_URL}/projects/${projectId}/logs/stream?${logQuery(containerId, after, 300)}`,
    {
      headers: { ...authHeaders(), Accept: "text/event-stream" },
      cache: "no-store",
      signal,
    },
  );
  if (res.status === 401) {
    await handleUnauthorized(res);
    throw new Error("Invalid or expired token");
  }
  if (!res.ok) throw await parseError(res, "Failed to load project logs");

  const contentType = res.headers.get("content-type") ?? "";
  if (!contentType.includes("text/event-stream")) {
    const data = (await res.json()) as { logs?: ProjectLog[] };
    onOpen?.();
    for (const entry of data.logs ?? []) onLog(entry);
    return "closed";
  }
  return readLogStream(res, onLog, onOpen);
}
