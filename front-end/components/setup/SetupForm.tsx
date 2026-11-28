"use client";

import { useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useAuthStore } from "@/lib/auth-store";
import { completeSetup, linkDomain } from "@/lib/api";
import { Cloud, InfoCircle, Key, Link as LinkIcon } from "iconoir-react";

const USERNAME_RE = /^[a-z0-9._-]{3,30}$/;
const SUBDOMAIN_RE = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;

export function SetupForm() {
  const router = useRouter();
  const setSession = useAuthStore((s) => s.setSession);

  const [displayName, setDisplayName] = useState("");
  const [username, setUsername] = useState("");
  const [email, setEmail] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [linkDomainEnabled, setLinkDomainEnabled] = useState(false);
  const [domain, setDomain] = useState("");
  const [subdomain, setSubdomain] = useState("cloud");
  const [apiToken, setApiToken] = useState("");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [setupTaken, setSetupTaken] = useState(false);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);

    const normalizedUsername = username.trim().toLowerCase();
    if (!displayName.trim()) {
      setError("Please enter a display name");
      return;
    }
    if (!USERNAME_RE.test(normalizedUsername)) {
      setError("Username must be 3-30 characters: lowercase letters, numbers, dot, underscore or hyphen");
      return;
    }
    if (!email.trim() || !email.includes("@")) {
      setError("Please enter a valid email address");
      return;
    }
    if (password.length < 8) {
      setError("Password must be at least 8 characters");
      return;
    }
    if (password !== confirmPassword) {
      setError("Passwords do not match");
      return;
    }
    if (linkDomainEnabled) {
      if (!domain.trim() || domain.includes("/") || !domain.includes(".")) {
        setError("Enter the domain exactly as it appears in Cloudflare, for example example.com");
        return;
      }
      const normalizedSubdomain = subdomain.trim().toLowerCase();
      if (normalizedSubdomain && !SUBDOMAIN_RE.test(normalizedSubdomain)) {
        setError("Subdomain must be a single label: lowercase letters, numbers and hyphens");
        return;
      }
      if (!apiToken.trim()) {
        setError("Enter a Cloudflare API token to link the domain");
        return;
      }
    }

    setLoading(true);
    try {
      const { token, user } = await completeSetup({
        email: email.trim(),
        username: normalizedUsername,
        display_name: displayName.trim(),
        password,
      });
      setSession({
        token,
        email: user.email,
        username: user.username,
        displayName: user.display_name,
      });

      if (linkDomainEnabled) {
        try {
          await linkDomain({
            domain: domain.trim().toLowerCase(),
            subdomain: subdomain.trim().toLowerCase(),
            api_token: apiToken.trim(),
          });
          router.replace("/admin/domains?linked=1");
        } catch (linkError) {
          const message =
            linkError instanceof Error ? linkError.message : "Could not link the domain";
          router.replace(`/admin/domains?link_error=${encodeURIComponent(message)}`);
        }
      } else {
        router.replace("/home");
      }
    } catch (err) {
      const status = (err as unknown as { status?: number }).status;
      if (status === 409) {
        setSetupTaken(true);
        setError("This instance already has an administrator. Sign in instead.");
      } else {
        setError(err instanceof Error ? err.message : "Could not create the administrator");
      }
    } finally {
      setLoading(false);
    }
  }

  return (
    <form onSubmit={handleSubmit} className="space-y-5">
      <div className="space-y-2">
        <Label htmlFor="display_name">Display name</Label>
        <Input
          id="display_name"
          type="text"
          autoComplete="name"
          placeholder="Ada Lovelace"
          value={displayName}
          onChange={(e) => setDisplayName(e.target.value)}
          disabled={loading || setupTaken}
          className="bg-card"
        />
      </div>
      <div className="space-y-2">
        <Label htmlFor="username">Username</Label>
        <Input
          id="username"
          type="text"
          autoComplete="username"
          placeholder="ada"
          value={username}
          onChange={(e) => setUsername(e.target.value)}
          disabled={loading || setupTaken}
          className="bg-card"
        />
        <p className="text-xs text-muted-foreground">
          3-30 characters: lowercase letters, numbers, dot, underscore or hyphen.
        </p>
      </div>
      <div className="space-y-2">
        <Label htmlFor="email">Email</Label>
        <Input
          id="email"
          type="email"
          autoComplete="email"
          placeholder="you@example.com"
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          disabled={loading || setupTaken}
          className="bg-card"
        />
      </div>
      <div className="space-y-2">
        <Label htmlFor="password">Password</Label>
        <Input
          id="password"
          type="password"
          autoComplete="new-password"
          placeholder="••••••••"
          value={password}
          onChange={(e) => setPassword(e.target.value)}
          disabled={loading || setupTaken}
          className="bg-card"
        />
        <p className="text-xs text-muted-foreground">At least 8 characters.</p>
      </div>
      <div className="space-y-2">
        <Label htmlFor="confirm_password">Confirm password</Label>
        <Input
          id="confirm_password"
          type="password"
          autoComplete="new-password"
          placeholder="••••••••"
          value={confirmPassword}
          onChange={(e) => setConfirmPassword(e.target.value)}
          disabled={loading || setupTaken}
          className="bg-card"
        />
      </div>
      <div className="space-y-3 rounded-xl border border-border bg-muted/30 p-4">
        <label className="flex cursor-pointer items-start gap-3">
          <input
            type="checkbox"
            checked={linkDomainEnabled}
            onChange={(e) => setLinkDomainEnabled(e.target.checked)}
            disabled={loading || setupTaken}
            className="mt-0.5 size-4 shrink-0 accent-primary"
          />
          <span className="space-y-0.5">
            <span className="flex items-center gap-1.5 text-sm font-medium">
              <LinkIcon className="h-4 w-4" />
              Link a Cloudflare domain
            </span>
            <span className="block text-xs text-muted-foreground">
              Optional. Publish TinyCloud on your own domain through a Cloudflare Tunnel.
              You can also do this later from Domains.
            </span>
          </span>
        </label>

        {linkDomainEnabled && (
          <div className="space-y-4 border-t border-border pt-4">
            <div className="space-y-2">
              <Label htmlFor="domain">Domain</Label>
              <Input
                id="domain"
                type="text"
                placeholder="example.com"
                autoComplete="off"
                spellCheck={false}
                value={domain}
                onChange={(e) => setDomain(e.target.value)}
                disabled={loading || setupTaken}
                className="bg-card"
              />
              <p className="text-xs text-muted-foreground">
                The zone must already be active in Cloudflare.
              </p>
            </div>
            <div className="space-y-2">
              <Label htmlFor="subdomain">Subdomain</Label>
              <Input
                id="subdomain"
                type="text"
                placeholder="cloud"
                autoComplete="off"
                spellCheck={false}
                value={subdomain}
                onChange={(e) => setSubdomain(e.target.value)}
                disabled={loading || setupTaken}
                className="bg-card"
              />
              <p className="text-xs text-muted-foreground">
                One label, for example <span className="font-mono">cloud</span>. Leave
                empty to use the apex domain.
              </p>
            </div>
            {domain.trim() && (
              <div className="flex items-center gap-2 rounded-md bg-card px-3 py-2 text-xs text-muted-foreground">
                <Cloud className="h-4 w-4 shrink-0" />
                <span className="truncate">
                  TinyCloud will be available at{" "}
                  <span className="font-medium text-foreground">
                    {subdomain.trim()
                      ? `${subdomain.trim().toLowerCase()}.${domain.trim().toLowerCase()}`
                      : domain.trim().toLowerCase()}
                  </span>
                </span>
              </div>
            )}
            <div className="space-y-2">
              <Label htmlFor="api_token">Cloudflare API token</Label>
              <div className="relative">
                <Key className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
                <Input
                  id="api_token"
                  type="password"
                  placeholder="Paste the API token"
                  autoComplete="off"
                  value={apiToken}
                  onChange={(e) => setApiToken(e.target.value)}
                  disabled={loading || setupTaken}
                  className="bg-card pl-8"
                />
              </div>
              <p className="flex items-start gap-1.5 text-xs text-muted-foreground">
                <InfoCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                <span>
                  Needs <span className="font-medium text-foreground">Zone Read</span>,{" "}
                  <span className="font-medium text-foreground">DNS Edit</span>,{" "}
                  <span className="font-medium text-foreground">Cloudflare Tunnel Edit</span>{" "}
                  and <span className="font-medium text-foreground">Analytics Read</span>. The
                  token is encrypted at rest and never shown again.
                </span>
              </p>
            </div>
          </div>
        )}
      </div>

      {error && (
        <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
          {error}
          {setupTaken && (
            <>
              {" "}
              <Link href="/login" className="font-medium underline underline-offset-4">
                Go to sign in
              </Link>
            </>
          )}
        </div>
      )}
      <Button type="submit" className="w-full" disabled={loading || setupTaken}>
        {loading ? "Creating administrator..." : "Create administrator"}
      </Button>
    </form>
  );
}
