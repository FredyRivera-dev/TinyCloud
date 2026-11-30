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
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import {
  CheckCircle,
  Globe,
  Link as LinkIcon,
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

function ConnectorBadge({ connector }: { connector: DomainConnector }) {
  if (connector.running) {
    return (
      <span className="inline-flex items-center gap-1.5 rounded-full bg-emerald-500/10 px-2 py-0.5 text-[11px] font-medium text-emerald-700 dark:text-emerald-400">
        <span className="h-1.5 w-1.5 rounded-full bg-emerald-500" />
        Connector running
      </span>
    );
  }
  if (connector.error) {
    return (
      <span
        className="inline-flex items-center gap-1.5 rounded-full bg-amber-500/10 px-2 py-0.5 text-[11px] font-medium text-amber-700 dark:text-amber-300"
        title={connector.error}
      >
        <span className="h-1.5 w-1.5 rounded-full bg-amber-500" />
        Connector error
      </span>
    );
  }
  return (
    <span className="inline-flex items-center gap-1.5 rounded-full bg-muted px-2 py-0.5 text-[11px] font-medium text-muted-foreground">
      <span className="h-1.5 w-1.5 rounded-full bg-muted-foreground" />
      Connector stopped
    </span>
  );
}

function NoticeBanner({ notice, onDismiss }: { notice: Notice; onDismiss: () => void }) {
  const Icon = notice.kind === "success" ? CheckCircle : WarningTriangle;
  return (
    <div
      className={cn(
        "flex items-start justify-between gap-3 rounded-md border px-3 py-2 text-sm",
        notice.kind === "success" &&
          "border-emerald-500/30 bg-emerald-500/10 text-emerald-700 dark:text-emerald-400",
        notice.kind === "warning" &&
          "border-amber-500/30 bg-amber-500/10 text-amber-700 dark:text-amber-300",
        notice.kind === "error" && "border-destructive/30 bg-destructive/10 text-destructive",
      )}
    >
      <span className="flex min-w-0 items-start gap-2">
        <Icon className="mt-0.5 h-4 w-4 shrink-0" />
        <span className="break-words">{notice.message}</span>
      </span>
      <button
        type="button"
        onClick={onDismiss}
        aria-label="Dismiss message"
        className="shrink-0 rounded p-0.5 opacity-70 hover:opacity-100"
      >
        <Xmark className="h-4 w-4" />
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

  const hasDomains = (accounts ?? []).some((account) => account.domains.length > 0);
  const loading = accounts === null && !fetchError;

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
          <div className="mx-auto w-full max-w-6xl space-y-10 px-4 py-6 lg:px-6">
            {notice && <NoticeBanner notice={notice} onDismiss={() => setNotice(null)} />}

            {fetchError && (
              <div className="flex items-center justify-between gap-3 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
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

            <section className="space-y-4">
              <div className="flex flex-wrap items-end justify-between gap-3">
                <div className="space-y-1">
                  <h3 className="flex items-center gap-2 text-base font-semibold tracking-tight">
                    <Network className="h-4 w-4" />
                    Linked domains
                  </h3>
                  <p className="text-xs text-muted-foreground">
                    Domains are grouped by Cloudflare account. One tunnel serves every hostname
                    in the same account.
                  </p>
                </div>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={handleRefresh}
                  disabled={refreshing}
                  className="shrink-0 gap-1.5"
                >
                  <Refresh className={cn("h-3.5 w-3.5", refreshing && "animate-spin")} />
                  Refresh
                </Button>
              </div>

              {loading ? (
                <div className="space-y-4">
                  <Skeleton className="h-40 w-full" />
                  <Skeleton className="h-40 w-full" />
                </div>
              ) : !hasDomains ? (
                <div className="flex flex-col items-center justify-center rounded-xl border border-dashed border-border bg-card px-6 py-16 text-center">
                  <div className="flex h-10 w-10 items-center justify-center rounded-full bg-muted">
                    <Globe className="h-5 w-5" />
                  </div>
                  <h3 className="mt-4 text-sm font-semibold">No domains linked</h3>
                  <p className="mt-1 max-w-md text-sm text-muted-foreground">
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
                  {(accounts ?? []).map((account) => (
                    <div
                      key={account.id}
                      className="overflow-hidden rounded-xl border border-border bg-card"
                    >
                      <div className="flex flex-wrap items-start justify-between gap-3 border-b border-border p-4">
                        <div className="min-w-0 space-y-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <h4 className="text-sm font-semibold">
                              {account.name || account.cf_account_id}
                            </h4>
                            <ConnectorBadge connector={account.connector} />
                          </div>
                          <p className="text-xs text-muted-foreground">
                            Account{" "}
                            <span className="font-mono">{account.cf_account_id}</span>
                            {account.tunnel_name && (
                              <>
                                {" "}
                                · Tunnel{" "}
                                <span className="font-mono">{account.tunnel_name}</span>
                              </>
                            )}
                          </p>
                          {!account.connector.running && account.connector.error && (
                            <p className="max-w-2xl break-words text-xs text-destructive">
                              {account.connector.error}
                            </p>
                          )}
                        </div>
                        <Button
                          variant="outline"
                          size="sm"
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
                              "h-3.5 w-3.5",
                              syncing !== null && syncing === account.domains[0]?.id && "animate-spin",
                            )}
                          />
                          Sync
                        </Button>
                      </div>

                      <div className="divide-y divide-border">
                        {account.domains.map((domain) => (
                          <div
                            key={domain.id}
                            className="flex flex-col gap-3 p-4 sm:flex-row sm:items-start sm:justify-between"
                          >
                            <div className="flex min-w-0 gap-3">
                              <div className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-md bg-muted">
                                <Globe className="h-4 w-4" />
                              </div>
                              <div className="min-w-0 space-y-1.5">
                                <div className="flex flex-wrap items-center gap-2">
                                  <span className="text-sm font-medium">{domain.name}</span>
                                  <span className="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase tracking-wide text-muted-foreground">
                                    Cloudflare zone
                                  </span>
                                </div>
                                <div className="space-y-1">
                                  {domain.routes.length === 0 ? (
                                    <p className="text-xs text-muted-foreground">
                                      No hostnames configured.
                                    </p>
                                  ) : (
                                    domain.routes.map((route) => (
                                      <div
                                        key={route.id}
                                        className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground"
                                      >
                                        <a
                                          href={`https://${route.hostname}`}
                                          target="_blank"
                                          rel="noreferrer"
                                          className="font-mono font-medium text-foreground hover:underline"
                                        >
                                          {route.hostname}
                                        </a>
                                        <span className="rounded bg-muted px-1.5 py-0.5 text-[10px] uppercase tracking-wide">
                                          {route.kind === "main" ? "main app" : "service"}
                                        </span>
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
                    </div>
                  ))}
                </div>
              )}
            </section>

            <DomainUsageSection
              usage={usage}
              loading={usageLoading}
              error={usageError}
              days={days}
              onDaysChange={handleDaysChange}
              hasDomains={hasDomains}
            />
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
