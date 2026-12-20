"use client";

import { useEffect, useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useAuthStore } from "@/lib/auth-store";
import {
  getDomains,
  getEmailSettings,
  saveEmailSettings,
  setupEmailDomain,
  verifyEmailDomain,
  sendTestEmail,
  type CloudflareAccount,
  type EmailSettings,
} from "@/lib/api";
import { AppSidebar } from "@/components/layout/AppSidebar";
import { AppHeader } from "@/components/layout/AppHeader";
import { Chip, Panel } from "@/components/stats/DashboardPanel";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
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
  Check,
  CheckCircle,
  Copy,
  Mail,
  Refresh,
  RefreshDouble,
  Send,
  WarningTriangle,
  Xmark,
} from "iconoir-react";

type Notice = {
  kind: "success" | "warning" | "error";
  message: string;
};

type Tone = "neutral" | "success" | "warning" | "danger" | "info";

function statusTone(status: string): Tone {
  switch (status.toLowerCase()) {
    case "verified":
      return "success";
    case "pending":
    case "not_started":
    case "temporary_failure":
      return "warning";
    case "failed":
      return "danger";
    default:
      return "neutral";
  }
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

function linkedDomainNames(accounts: CloudflareAccount[]): string[] {
  return accounts.flatMap((account) => account.domains.map((domain) => domain.name));
}

export default function EmailPage() {
  const router = useRouter();
  const token = useAuthStore((s) => s.token);
  const role = useAuthStore((s) => s.role);
  const accountEmail = useAuthStore((s) => s.email);

  const [settings, setSettings] = useState<EmailSettings | null>(null);
  const [accounts, setAccounts] = useState<CloudflareAccount[]>([]);
  const [fetchError, setFetchError] = useState<string | null>(null);
  const [notice, setNotice] = useState<Notice | null>(null);

  const [enabled, setEnabled] = useState(false);
  const [apiKey, setApiKey] = useState("");
  const [fromAddress, setFromAddress] = useState("");
  const [fromName, setFromName] = useState("");
  const [saving, setSaving] = useState(false);

  const [domain, setDomain] = useState("");
  const [settingUp, setSettingUp] = useState(false);
  const [verifying, setVerifying] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testOpen, setTestOpen] = useState(false);
  const [copied, setCopied] = useState<string | null>(null);

  const domainNames = useMemo(() => linkedDomainNames(accounts), [accounts]);
  const at = fromAddress.indexOf("@");
  const localPart = at === -1 ? fromAddress : fromAddress.slice(0, at);
  const senderDomain = domain || (at === -1 ? "" : fromAddress.slice(at + 1));

  function updateLocalPart(value: string) {
    if (!value) {
      setFromAddress("");
      return;
    }
    setFromAddress(senderDomain ? `${value}@${senderDomain}` : value);
  }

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
    if (!token || role !== "admin") return;
    let cancelled = false;
    async function load() {
      try {
        const [emailSettings, domainAccounts] = await Promise.all([getEmailSettings(), getDomains()]);
        if (cancelled) return;
        setSettings(emailSettings);
        setAccounts(domainAccounts);
        setEnabled(emailSettings.enabled);
        setFromAddress(emailSettings.from_address);
        setFromName(emailSettings.from_name);
        const names = linkedDomainNames(domainAccounts);
        const at = emailSettings.from_address.indexOf("@");
        const storedDomain = at === -1 ? "" : emailSettings.from_address.slice(at + 1);
        setDomain(
          (previous) =>
            previous ||
            (names.includes(storedDomain) ? storedDomain : "") ||
            emailSettings.domain_name ||
            names[0] ||
            "",
        );
        setFetchError(null);
      } catch (err) {
        if (!cancelled) {
          setFetchError(err instanceof Error ? err.message : "Failed to load email settings");
        }
      }
    }
    void load();
    return () => {
      cancelled = true;
    };
  }, [token, role]);

  async function copyValue(value: string) {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(value);
      window.setTimeout(() => setCopied((current) => (current === value ? null : current)), 1500);
    } catch {
      // Clipboard access can be denied; the value stays selectable.
    }
  }

  async function handleSave() {
    setSaving(true);
    setNotice(null);
    try {
      const updated = await saveEmailSettings({
        enabled,
        api_key: apiKey.trim() || undefined,
        from_address: fromAddress.trim(),
        from_name: fromName.trim(),
      });
      setSettings(updated);
      setEnabled(updated.enabled);
      setFromAddress(updated.from_address);
      setFromName(updated.from_name);
      setApiKey("");
      setNotice({ kind: "success", message: "Email settings saved." });
    } catch (err) {
      setNotice({ kind: "error", message: err instanceof Error ? err.message : "Could not save email settings" });
    } finally {
      setSaving(false);
    }
  }

  async function handleSetupDomain() {
    if (!domain) return;
    setSettingUp(true);
    setNotice(null);
    try {
      const result = await setupEmailDomain(domain);
      setSettings(result.settings);
      setNotice({
        kind: "success",
        message: `Domain ${domain} configured. ${result.dns.length} DNS record${result.dns.length === 1 ? "" : "s"} published in Cloudflare. Verification can take a few minutes.`,
      });
    } catch (err) {
      setNotice({ kind: "error", message: err instanceof Error ? err.message : "Could not set up the sending domain" });
    } finally {
      setSettingUp(false);
    }
  }

  async function handleVerify() {
    setVerifying(true);
    setNotice(null);
    try {
      const updated = await verifyEmailDomain();
      setSettings(updated);
      setNotice({
        kind: updated.domain_status === "verified" ? "success" : "warning",
        message:
          updated.domain_status === "verified"
            ? "Sending domain verified."
            : `Verification requested. Current status: ${updated.domain_status || "unknown"}. DNS may need a few minutes to propagate.`,
      });
    } catch (err) {
      setNotice({ kind: "error", message: err instanceof Error ? err.message : "Could not verify the sending domain" });
    } finally {
      setVerifying(false);
    }
  }

  async function handleTest() {
    setTesting(true);
    setNotice(null);
    try {
      await sendTestEmail();
      setTestOpen(true);
    } catch (err) {
      setNotice({ kind: "error", message: err instanceof Error ? err.message : "Could not send the test email" });
    } finally {
      setTesting(false);
    }
  }

  if (role !== "admin") {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <RefreshDouble className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  const loading = settings === null && !fetchError;

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <AppSidebar active="email" />
      <div className="flex min-h-screen min-w-0 flex-1 flex-col">
        <AppHeader title="Email" description="Deployment notifications through Resend" />
        <main className="flex-1 bg-background">
          <div className="mx-auto w-full max-w-4xl space-y-6 px-4 py-6 lg:px-6">
            {notice && <NoticeBanner notice={notice} onDismiss={() => setNotice(null)} />}

            {fetchError && (
              <div className="rounded-lg border border-destructive/25 bg-destructive/10 px-4 py-3 text-sm text-destructive">
                {fetchError}
              </div>
            )}

            {loading ? (
              <div className="space-y-4">
                <Skeleton className="h-56 w-full rounded-lg" />
                <Skeleton className="h-56 w-full rounded-lg" />
              </div>
            ) : settings ? (
              <>
                <Panel
                  title="Sender"
                  rightLabel={settings.api_key_set ? "API key stored" : "No API key"}
                >
                  <div className="grid gap-4 px-2.5 py-3 sm:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="from-name">From name</Label>
                      <Input
                        id="from-name"
                        value={fromName}
                        onChange={(event) => setFromName(event.target.value)}
                        placeholder="TinyCloud"
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="from-address">From address</Label>
                      <div className="flex items-stretch">
                        <Input
                          id="from-address"
                          type="text"
                          autoComplete="off"
                          value={localPart}
                          onChange={(event) => updateLocalPart(event.target.value)}
                          placeholder="alerts"
                          className="rounded-r-none"
                        />
                        <span className="flex items-center rounded-r-md border border-l-0 border-border bg-muted/40 px-2.5 text-xs text-muted-foreground">
                          @{senderDomain || "your-domain"}
                        </span>
                      </div>
                      <p className="text-[11px] text-muted-foreground">
                        The address always uses the sending domain.
                      </p>
                    </div>
                    <div className="space-y-1.5 sm:col-span-2">
                      <Label htmlFor="api-key">1. Resend API key</Label>
                      <Input
                        id="api-key"
                        type="password"
                        autoComplete="off"
                        value={apiKey}
                        onChange={(event) => setApiKey(event.target.value)}
                        placeholder={
                          settings.api_key_set
                            ? "Stored key, leave empty to keep it"
                            : "re_..."
                        }
                      />
                      <p className="text-[11px] text-muted-foreground">
                        A full access key is needed to create the sending domain automatically. A
                        sending access key works once the domain is set up.
                      </p>
                    </div>
                    <label className="flex items-center gap-2 text-xs text-muted-foreground sm:col-span-2">
                      <input
                        type="checkbox"
                        checked={enabled}
                        onChange={(event) => setEnabled(event.target.checked)}
                        className="size-4 rounded border-border accent-violet-500"
                      />
                      Send an email when a deployment fails
                    </label>
                  </div>
                  <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 px-2.5 py-2.5">
                    <p className="text-[11px] text-muted-foreground">
                      Project owners and the user who requested the deployment receive the notice.
                    </p>
                    <Button size="sm" onClick={() => void handleSave()} disabled={saving}>
                      {saving ? "Saving..." : "Save"}
                    </Button>
                  </div>
                </Panel>

                <Panel title="Sending domain" rightLabel={settings.domain_name || "Not configured"}>
                  <div className="space-y-3 px-2.5 py-3">
                    <p className="max-w-2xl text-xs text-muted-foreground">
                      2. Pick a domain linked in Domains. TinyCloud creates it in Resend and publishes
                      its MX, SPF and DKIM records in Cloudflare with the stored token.
                    </p>
                    <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
                      <div className="min-w-0 flex-1 space-y-1.5">
                        <Label>Domain</Label>
                        {domainNames.length > 0 ? (
                          <Select
                            value={domain}
                            onValueChange={(value) => {
                              const next = value ?? "";
                              setDomain(next);
                              if (localPart) setFromAddress(`${localPart}@${next}`);
                            }}
                          >
                            <SelectTrigger className="h-8 w-full border-border bg-transparent text-xs">
                              <SelectValue placeholder="Select a linked domain" />
                            </SelectTrigger>
                            <SelectContent>
                              {domainNames.map((name) => (
                                <SelectItem key={name} value={name}>
                                  {name}
                                </SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        ) : (
                          <p className="text-xs text-muted-foreground">
                            No domains linked yet.{" "}
                            <Link href="/admin/domains" className="underline underline-offset-3 hover:text-foreground">
                              Link one in Domains
                            </Link>{" "}
                            first.
                          </p>
                        )}
                      </div>
                      <Button
                        size="sm"
                        className="shrink-0 gap-1.5"
                        onClick={() => void handleSetupDomain()}
                        disabled={!domain || settingUp || !settings.api_key_set}
                        title={settings.api_key_set ? undefined : "Save a Resend API key first"}
                      >
                        <Mail className="h-3.5 w-3.5" />
                        {settingUp ? "Setting up..." : "Set up domain and DNS"}
                      </Button>
                      {settings.domain_name && (
                        <Button
                          variant="outline"
                          size="sm"
                          className="shrink-0 gap-1.5"
                          onClick={() => void handleVerify()}
                          disabled={verifying}
                        >
                          <Refresh className={cn("h-3.5 w-3.5", verifying && "animate-spin")} />
                          Verify
                        </Button>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-2">
                      <Chip tone={settings.domain_name ? statusTone(settings.domain_status) : "neutral"}>
                        {settings.domain_name ? settings.domain_status || "unknown" : "not configured"}
                      </Chip>
                      {settings.domain_name ? (
                        <span className="text-[11px] text-muted-foreground">
                          Resend domain <span className="font-mono">{settings.domain_name}</span>
                        </span>
                      ) : (
                        <span className="text-[11px] text-muted-foreground">
                          {settings.api_key_set
                            ? "No sending domain configured."
                            : "Save a Resend API key to set up a sending domain."}
                        </span>
                      )}
                      {settings.last_checked_at && (
                        <span className="text-[11px] text-muted-foreground">
                          Checked {new Date(settings.last_checked_at).toLocaleString()}
                        </span>
                      )}
                    </div>
                    {settings.last_error && (
                      <p className="break-words text-[11px] text-destructive">{settings.last_error}</p>
                    )}
                  </div>

                  {settings.records.length > 0 && (
                    <div className="border-t border-border/60 pt-1">
                      <div className="px-2.5 py-2 text-[11px] font-medium text-muted-foreground">
                        DNS records requested by Resend
                      </div>
                      {settings.records.map((record, index) => (
                        <div
                          key={`${record.type}-${record.name}-${index}`}
                          className="flex flex-wrap items-center gap-2 border-t border-border/40 px-2.5 py-2"
                        >
                          <Chip tone="info">{record.type}</Chip>
                          <span className="font-mono text-[11px]">{record.name}</span>
                          <span
                            className="min-w-0 flex-1 truncate font-mono text-[11px] text-muted-foreground"
                            title={record.value}
                          >
                            {record.value}
                          </span>
                          <button
                            type="button"
                            onClick={() => void copyValue(record.value)}
                            aria-label="Copy record value"
                            className="shrink-0 text-muted-foreground hover:text-foreground"
                          >
                            {copied === record.value ? (
                              <Check className="h-3.5 w-3.5" />
                            ) : (
                              <Copy className="h-3.5 w-3.5" />
                            )}
                          </button>
                          <Chip tone={statusTone(record.status)}>{record.status}</Chip>
                        </div>
                      ))}
                    </div>
                  )}
                </Panel>

                <div className="flex items-center justify-between gap-3 rounded-lg border border-border/60 px-4 py-3">
                  <div className="min-w-0">
                    <p className="text-xs font-medium">Test delivery</p>
                    <p className="text-[11px] text-muted-foreground">
                      Sends a message to your account address with the saved sender. If it lands in
                      spam, mark it as not spam.
                    </p>
                  </div>
                  <Button
                    variant="outline"
                    size="sm"
                    className="shrink-0 gap-1.5"
                    onClick={() => void handleTest()}
                    disabled={testing}
                  >
                    <Send className="h-3.5 w-3.5" />
                    {testing ? "Sending..." : "Send test"}
                  </Button>
                </div>
              </>
            ) : null}
          </div>
        </main>
      </div>

      <Dialog open={testOpen} onOpenChange={setTestOpen}>
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>Test email sent</DialogTitle>
            <DialogDescription>
              The message was sent to {accountEmail || "your account address"} with the saved
              sender.
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2 text-xs text-muted-foreground">
            <p>It can take a minute to arrive. If it landed in spam, open it and choose</p>
            <p className="font-medium text-foreground">Mark as not spam</p>
            <p>
              and add the sender to your contacts. That trains your mail provider so deployment
              notices reach your inbox. TinyCloud cannot do that for you.
            </p>
            {fromAddress && (
              <p className="rounded-md border bg-muted/40 px-2.5 py-2 font-mono text-[11px] text-foreground">
                {fromAddress}
              </p>
            )}
          </div>
          <DialogFooter>
            <Button onClick={() => setTestOpen(false)}>Got it</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
