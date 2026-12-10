"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { useAuthStore } from "@/lib/auth-store";
import {
  getDomains,
  getDomainUsage,
  syncDomain,
  type CloudflareAccount,
  type DomainConnector,
  type DomainUsage,
  type LinkedDomain,
  type LinkDomainResult,
} from "@/lib/api";
import { AppSidebar } from "@/components/layout/AppSidebar";
import { AppHeader } from "@/components/layout/AppHeader";
import { LinkDomainDialog } from "@/components/domains/LinkDomainDialog";
import { UnlinkDomainDialog } from "@/components/domains/UnlinkDomainDialog";
import { DomainUsageSection } from "@/components/domains/DomainUsageSection";
import { Chip, Panel } from "@/components/stats/DashboardPanel";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import {
  Calendar,
  CheckCircle,
  Copy,
  Globe,
  Link as LinkIcon,
  MoreHoriz,
  Network,
  Refresh,
  RefreshDouble,
  Trash,
  WarningTriangle,
  Xmark,
} from "iconoir-react";

type Notice = {
  kind: "success" | "warning" | "error";
  message: string;
};

type UnlinkTarget = {
  accountId: string;
  accountName: string;
  domain: LinkedDomain;
  lastInAccount: boolean;
};

type ConnectorTone = "success" | "warning" | "neutral";

const CONNECTOR_DOT: Record<ConnectorTone, string> = {
  success: "bg-emerald-400",
  warning: "bg-amber-400",
  neutral: "bg-muted-foreground",
};

function ConnectorBadge({ connector }: { connector: DomainConnector }) {
  if (connector.running) return <Chip tone="success">Connector running</Chip>;
  if (connector.error) {
    return (
      <span title={connector.error}>
        <Chip tone="warning">Connector error</Chip>
      </span>
    );
  }
  return <Chip>Connector stopped</Chip>;
}

function NoticeBanner({ notice, onDismiss }: { notice: Notice; onDismiss: () => void }) {
  const Icon = notice.kind === "success" ? CheckCircle : WarningTriangle;
  return (
    <div
      className={cn(
        "flex items-start justify-between gap-3 rounded-lg border px-4 py-3 text-xs",
        notice.kind === "success" && "border-emerald-500/20 bg-emerald-500/[0.06] text-emerald-300",
        notice.kind === "warning" && "border-amber-500/20 bg-amber-500/[0.06] text-amber-300",
        notice.kind === "error" && "border-destructive/25 bg-destructive/10 text-destructive",
      )}
    >
      <span className="flex min-w-0 items-start gap-2">
        <Icon className="mt-0.5 h-3.5 w-3.5 shrink-0" />
        <span className="break-words">{notice.message}</span>
      </span>
      <button
        type="button"
        onClick={onDismiss}
        aria-label="Dismiss message"
        className="shrink-0 rounded p-0.5 opacity-70 hover:opacity-100"
      >
        <Xmark className="h-3.5 w-3.5" />
      </button>
    </div>
  );
}

export default function DomainsPage() {
  const router = useRouter();
  const token = useAuthStore((s) => s.token);
  const role = useAuthStore((s) => s.role);

  const [accounts, setAccounts] = useState<CloudflareAccount[] | null>(null);
  const [fetchError, setFetchError] = useState<string | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const [syncing, setSyncing] = useState<string | null>(null);
  const [notice, setNotice] = useState<Notice | null>(null);
  const [linkOpen, setLinkOpen] = useState(false);
  const [unlinkTarget, setUnlinkTarget] = useState<UnlinkTarget | null>(null);

  const [days, setDays] = useState("7");
  const [usage, setUsage] = useState<DomainUsage | null>(null);
  const [usageLoading, setUsageLoading] = useState(true);
  const [usageError, setUsageError] = useState<string | null>(null);

  useEffect(() => {
    if (token === null) {
      const timer = setTimeout(() => {
        const current = useAuthStore.getState();
        if (!current.token) router.replace("/login");
        else if (current.role !== "admin") router.replace("/home");
      }, 100);
      return () => clearTimeout(timer);
    }
    if (!token) router.replace("/login");
    else if (role !== "admin") router.replace("/home");
  }, [token, role, router]);

  useEffect(() => {
    const params = new URLSearchParams(window.location.search);
    const linkError = params.get("link_error");
    const linked = params.get("linked") === "1";
    if (linkError || linked) {
      window.history.replaceState({}, "", "/admin/domains");
    }
    if (!linkError && !linked) return;
    // Defer the state update so the effect only synchronizes the URL and the
    // banner update happens outside the render commit.
    const timer = setTimeout(() => {
      if (linkError) {
        setNotice({
          kind: "error",
          message: `The administrator was created, but the domain could not be linked: ${linkError}. You can retry from this page.`,
        });
      } else {
        setNotice({
          kind: "success",
          message: "Domain linked. Cloudflare DNS and the tunnel are configured.",
        });
      }
    }, 0);
    return () => clearTimeout(timer);
  }, []);

  const loadDomains = useCallback(async () => {
    try {
      const list = await getDomains();
      setAccounts(list);
      setFetchError(null);
    } catch (err) {
      setFetchError(err instanceof Error ? err.message : "Failed to load domains");
    }
  }, []);

  const loadUsage = useCallback(async (range: number) => {
    setUsageLoading(true);
    try {
      const data = await getDomainUsage(range);
      setUsage(data);
      setUsageError(null);
    } catch (err) {
      setUsageError(err instanceof Error ? err.message : "Failed to load usage");
    } finally {
      setUsageLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!token || role !== "admin") return;
    let cancelled = false;
    async function load() {
      try {
        const list = await getDomains();
        if (cancelled) return;
        setAccounts(list);
        setFetchError(null);
      } catch (err) {
        if (!cancelled) {
          setFetchError(err instanceof Error ? err.message : "Failed to load domains");
        }
      }
    }
    void load();
    return () => {
      cancelled = true;
    };
  }, [token, role]);

  useEffect(() => {
    if (!token || role !== "admin") return;
    let cancelled = false;
    async function load() {
      try {
        const data = await getDomainUsage(Number(days));
        if (cancelled) return;
        setUsage(data);
        setUsageError(null);
      } catch (err) {
        if (!cancelled) {
          setUsageError(err instanceof Error ? err.message : "Failed to load usage");
        }
      } finally {
        if (!cancelled) setUsageLoading(false);
      }
    }
    void load();
    return () => {
      cancelled = true;
    };
  }, [token, role, days]);

  function handleDaysChange(value: string) {
    if (value === days) return;
    setUsageLoading(true);
    setDays(value);
  }

  function replaceAccount(account: CloudflareAccount) {
    setAccounts((prev) => {
      const list = prev ?? [];
      const index = list.findIndex((item) => item.id === account.id);
      if (index === -1) return [...list, account];
      const next = [...list];
      next[index] = account;
      return next;
    });
  }

  async function handleRefresh() {
    setRefreshing(true);
    try {
      await Promise.all([loadDomains(), loadUsage(Number(days))]);
    } finally {
      setRefreshing(false);
    }
  }

  function handleLinked(result: LinkDomainResult) {
    replaceAccount(result.account);
    if (result.warnings && result.warnings.length > 0) {
      setNotice({ kind: "warning", message: result.warnings.join(" ") });
    } else {
      setNotice({
        kind: "success",
        message: `Linked ${result.domain.name}. Cloudflare DNS and the tunnel are configured.`,
      });
    }
    void loadUsage(Number(days));
    void loadDomains();
  }

  async function handleSync(domainId: string, label: string) {
    setSyncing(domainId);
    try {
      const result = await syncDomain(domainId);
      replaceAccount(result.account);
      if (result.warnings && result.warnings.length > 0) {
        setNotice({ kind: "warning", message: result.warnings.join(" ") });
      } else {
        setNotice({ kind: "success", message: `Synced ${label}.` });
      }
      void loadUsage(Number(days));
    } catch (err) {
      setNotice({
        kind: "error",
        message: err instanceof Error ? err.message : `Could not sync ${label}`,
      });
    } finally {
      setSyncing(null);
    }
  }

  function handleUnlinked(domain: LinkedDomain, accountId: string) {
    setAccounts((prev) =>
      (prev ?? []).flatMap((account) => {
        if (account.id !== accountId) return [account];
        const domains = account.domains.filter((item) => item.id !== domain.id);
        return domains.length === 0 ? [] : [{ ...account, domains }];
      }),
    );
    setNotice({ kind: "success", message: `Unlinked ${domain.name}.` });
    void loadDomains();
    void loadUsage(Number(days));
  }

  if (token === null && accounts === null) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <RefreshDouble className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  if (role !== "admin") {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <RefreshDouble className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  const accountList = accounts ?? [];
  const hasDomains = accountList.some((account) => account.domains.length > 0);
  const loading = accounts === null && !fetchError;
  const domainCount = accountList.reduce((total, account) => total + account.domains.length, 0);
  const hostnameCount = accountList.reduce(
    (total, account) =>
      total + account.domains.reduce((sum, domain) => sum + domain.routes.length, 0),
    0,
  );
  const connectors = accountList.map((account) => account.connector);
  const connectorTone: ConnectorTone = connectors.some((connector) => connector.running)
    ? "success"
    : connectors.some((connector) => connector.error)
      ? "warning"
      : "neutral";
  const connectorLabel =
    connectors.length === 0
      ? "No connector"
      : connectorTone === "success"
        ? "Connector running"
        : connectorTone === "warning"
          ? "Connector error"
          : "Connector stopped";

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <AppSidebar active="domains" />
      <div className="flex min-h-screen min-w-0 flex-1 flex-col">
        <AppHeader
          title="Domains"
          description="Publish TinyCloud on Cloudflare domains"
          action={{ label: "Link domain", onClick: () => setLinkOpen(true) }}
        />
        <main className="flex-1 bg-background">
          <div className="mx-auto w-full max-w-6xl space-y-6 px-4 py-6 lg:px-6">
            {notice && <NoticeBanner notice={notice} onDismiss={() => setNotice(null)} />}

            {fetchError && (
              <div className="flex items-center justify-between gap-3 rounded-lg border border-destructive/25 bg-destructive/10 px-4 py-3 text-sm text-destructive">
                <span className="min-w-0 break-words">{fetchError}</span>
                <Button
                  variant="outline"
                  size="xs"
                  className="shrink-0"
                  onClick={() => void handleRefresh()}
                >
                  Retry
                </Button>
              </div>
            )}

            <div className="flex flex-wrap items-center justify-between gap-3">
              <div className="flex min-w-0 items-center gap-2">
                <div className="relative shrink-0">
                  <span className="flex size-7 items-center justify-center rounded-md border border-border bg-black text-muted-foreground">
                    <Network className="h-3.5 w-3.5" />
                  </span>
                  <span
                    className={cn(
                      "absolute -right-0.5 -bottom-0.5 size-2.5 rounded-full border-2 border-black",
                      CONNECTOR_DOT[connectorTone],
                    )}
                  />
                </div>
                <span className="text-sm font-medium">All domains</span>
                <span className="text-xs text-muted-foreground">·</span>
                <span className="whitespace-nowrap text-xs text-muted-foreground">
                  {loading
                    ? "Loading domains"
                    : `${domainCount} domain${domainCount === 1 ? "" : "s"} · ${hostnameCount} hostname${hostnameCount === 1 ? "" : "s"}`}
                </span>
              </div>

              <div className="flex items-center gap-2">
                <span className="hidden items-center gap-1.5 rounded-md border border-border bg-muted/30 px-2 py-1 text-[11px] font-medium text-muted-foreground sm:inline-flex">
                  <span className={cn("size-1.5 rounded-full", CONNECTOR_DOT[connectorTone])} />
                  {connectorLabel}
                </span>
                <Button
                  type="button"
                  variant="outline"
                  size="icon-sm"
                  aria-label="Refresh domains"
                  onClick={() => void handleRefresh()}
                  disabled={refreshing}
                >
                  <Refresh className={cn("h-3.5 w-3.5", refreshing && "animate-spin")} />
                </Button>
                <DropdownMenu>
                  <DropdownMenuTrigger
                    className="flex h-8 w-8 items-center justify-center rounded-md border border-border text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
                    aria-label="Domain actions"
                  >
                    <MoreHoriz className="h-3.5 w-3.5" />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="min-w-44">
                    <DropdownMenuItem onClick={() => void handleRefresh()}>
                      <Refresh className="h-3.5 w-3.5" />
                      Refresh data
                    </DropdownMenuItem>
                    <DropdownMenuItem
                      onClick={() => {
                        if (typeof navigator !== "undefined" && navigator.clipboard) {
                          void navigator.clipboard.writeText(window.location.href);
                        }
                      }}
                    >
                      <Copy className="h-3.5 w-3.5" />
                      Copy page URL
                    </DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem disabled>
                      <Network className="h-3.5 w-3.5" />
                      Cloudflare connector
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
            </div>

            {loading ? (
              <div className="space-y-4">
                <Skeleton className="h-44 w-full rounded-lg" />
                <Skeleton className="h-44 w-full rounded-lg" />
              </div>
            ) : !hasDomains ? (
              <div className="flex flex-col items-center justify-center rounded-lg border border-dashed border-border bg-black px-6 py-20 text-center">
                <Globe className="h-6 w-6 text-muted-foreground" />
                <p className="mt-3 text-sm font-medium">No domains linked</p>
                <p className="mt-1 max-w-md text-xs text-muted-foreground">
                  Link a Cloudflare domain to serve TinyCloud on your own hostname through a
                  tunnel. DNS and the connector are configured for you.
                </p>
                <Button className="mt-4 gap-1.5" onClick={() => setLinkOpen(true)}>
                  <LinkIcon className="h-4 w-4" />
                  Link domain
                </Button>
              </div>
            ) : (
              <div className="space-y-4">
                {accountList.map((account) => (
                  <Panel
                    key={account.id}
                    title={account.name || account.cf_account_id}
                    rightLabel={`${account.domains.length} domain${account.domains.length === 1 ? "" : "s"}`}
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2 px-2.5 py-2">
                      <div className="flex min-w-0 flex-wrap items-center gap-2">
                        <ConnectorBadge connector={account.connector} />
                        <span className="text-[11px] text-muted-foreground">
                          Account <span className="font-mono">{account.cf_account_id}</span>
                        </span>
                        {account.tunnel_name && (
                          <span className="text-[11px] text-muted-foreground">
                            Tunnel <span className="font-mono">{account.tunnel_name}</span>
                          </span>
                        )}
                      </div>
                      <Button
                        variant="outline"
                        size="xs"
                        onClick={() =>
                          void handleSync(
                            account.domains[0]?.id ?? "",
                            account.name || account.cf_account_id,
                          )
                        }
                        disabled={syncing !== null || account.domains.length === 0}
                        className="shrink-0 gap-1.5"
                      >
                        <Refresh
                          className={cn(
                            "h-3 w-3",
                            syncing !== null &&
                              syncing === account.domains[0]?.id &&
                              "animate-spin",
                          )}
                        />
                        Sync
                      </Button>
                    </div>

                    {!account.connector.running && account.connector.error && (
                      <p className="px-2.5 pb-2 text-[11px] text-destructive">
                        {account.connector.error}
                      </p>
                    )}

                    <div className="mt-1 border-t border-border/60 pt-1">
                      {account.domains.map((domain) => (
                        <div
                          key={domain.id}
                          className="flex flex-col gap-3 rounded-md px-2.5 py-3 transition-colors hover:bg-muted/50 sm:flex-row sm:items-start sm:justify-between"
                        >
                          <div className="flex min-w-0 gap-3">
                            <div className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-md border border-border bg-black text-muted-foreground">
                              <Globe className="h-3.5 w-3.5" />
                            </div>
                            <div className="min-w-0 space-y-1.5">
                              <div className="flex flex-wrap items-center gap-2">
                                <span className="text-[13px] font-medium">{domain.name}</span>
                                <Chip>Cloudflare zone</Chip>
                              </div>
                              <div className="space-y-1">
                                {domain.routes.length === 0 ? (
                                  <p className="text-[11px] text-muted-foreground">
                                    No hostnames configured.
                                  </p>
                                ) : (
                                  domain.routes.map((route) => (
                                    <div
                                      key={route.id}
                                      className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[11px] text-muted-foreground"
                                    >
                                      <a
                                        href={`https://${route.hostname}`}
                                        target="_blank"
                                        rel="noreferrer"
                                        className="font-mono font-medium text-foreground hover:underline"
                                      >
                                        {route.hostname}
                                      </a>
                                      <Chip tone={route.kind === "main" ? "info" : "neutral"}>
                                        {route.kind === "main" ? "main app" : "service"}
                                      </Chip>
                                      <span className="truncate">→ {route.target}</span>
                                    </div>
                                  ))
                                )}
                              </div>
                            </div>
                          </div>

                          <div className="flex shrink-0 items-center gap-1 self-start">
                            <Button
                              variant="ghost"
                              size="xs"
                              onClick={() => void handleSync(domain.id, domain.name)}
                              disabled={syncing !== null}
                              className="gap-1"
                            >
                              <Refresh
                                className={cn(
                                  "h-3 w-3",
                                  syncing === domain.id && "animate-spin",
                                )}
                              />
                              Sync
                            </Button>
                            <Button
                              variant="ghost"
                              size="xs"
                              onClick={() =>
                                setUnlinkTarget({
                                  accountId: account.id,
                                  accountName: account.name || account.cf_account_id,
                                  domain,
                                  lastInAccount: account.domains.length === 1,
                                })
                              }
                              disabled={syncing !== null}
                              className="gap-1 text-destructive hover:text-destructive"
                            >
                              <Trash className="h-3 w-3" />
                              Unlink
                            </Button>
                          </div>
                        </div>
                      ))}
                    </div>
                  </Panel>
                ))}
              </div>
            )}

            {hasDomains && (
              <section className="space-y-4 pt-2">
                <div className="flex flex-wrap items-end justify-between gap-3">
                  <div className="space-y-1">
                    <h2 className="text-base font-semibold tracking-tight">Usage</h2>
                    <p className="max-w-2xl text-xs text-muted-foreground">
                      Traffic through Cloudflare for every linked hostname. Values are estimates
                      from Cloudflare&apos;s sampled HTTP analytics.
                    </p>
                  </div>
                  <Select value={days} onValueChange={(value) => handleDaysChange(value ?? "7")}>
                    <SelectTrigger className="h-8 gap-1.5 border-border bg-transparent text-xs">
                      <Calendar className="h-3.5 w-3.5 text-muted-foreground" />
                      <SelectValue placeholder="Range" />
                    </SelectTrigger>
                    <SelectContent align="end">
                      <SelectItem value="7">Last 7 days</SelectItem>
                      <SelectItem value="14">Last 14 days</SelectItem>
                      <SelectItem value="30">Last 30 days</SelectItem>
                    </SelectContent>
                  </Select>
                </div>

                <DomainUsageSection
                  usage={usage}
                  loading={usageLoading}
                  error={usageError}
                  hasDomains={hasDomains}
                />
              </section>
            )}
          </div>
        </main>
      </div>

      <LinkDomainDialog open={linkOpen} onOpenChange={setLinkOpen} onLinked={handleLinked} />
      <UnlinkDomainDialog
        target={unlinkTarget}
        onOpenChange={(open) => {
          if (!open) setUnlinkTarget(null);
        }}
        onUnlinked={handleUnlinked}
      />
    </div>
  );
}
