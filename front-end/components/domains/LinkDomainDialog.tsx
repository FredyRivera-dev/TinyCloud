"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { linkDomain, type LinkDomainResult } from "@/lib/api";
import { Cloud, InfoCircle, Key, RefreshDouble } from "iconoir-react";

const SUBDOMAIN_RE = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/;
const RESERVED = new Set(["api", "www", "mail", "smtp", "imap", "pop", "ftp", "admin"]);

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onLinked: (result: LinkDomainResult) => void;
};

export function LinkDomainDialog({ open, onOpenChange, onLinked }: Props) {
  const [domain, setDomain] = useState("");
  const [subdomain, setSubdomain] = useState("cloud");
  const [apiToken, setApiToken] = useState("");
  const [formError, setFormError] = useState<string | null>(null);
  const [linking, setLinking] = useState(false);

  function reset() {
    setDomain("");
    setSubdomain("cloud");
    setApiToken("");
    setFormError(null);
  }

  function handleOpenChange(next: boolean) {
    onOpenChange(next);
    if (!next) reset();
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    const normalizedDomain = domain.trim().toLowerCase().replace(/\.$/, "");
    const normalizedSubdomain = subdomain.trim().toLowerCase();

    if (!normalizedDomain || normalizedDomain.includes("/") || !normalizedDomain.includes(".")) {
      setFormError("Enter the domain exactly as it appears in Cloudflare, for example example.com");
      return;
    }
    if (normalizedSubdomain) {
      if (!SUBDOMAIN_RE.test(normalizedSubdomain)) {
        setFormError("Subdomain must be one label: lowercase letters, numbers and hyphens");
        return;
      }
      if (RESERVED.has(normalizedSubdomain)) {
        setFormError(`Subdomain "${normalizedSubdomain}" is reserved`);
        return;
      }
    }

    setFormError(null);
    setLinking(true);
    try {
      const result = await linkDomain({
        domain: normalizedDomain,
        subdomain: normalizedSubdomain,
        api_token: apiToken.trim(),
      });
      onLinked(result);
      handleOpenChange(false);
    } catch (err) {
      setFormError(err instanceof Error ? err.message : "Could not link the domain");
    } finally {
      setLinking(false);
    }
  }

  const hostname = domain.trim()
    ? subdomain.trim()
      ? `${subdomain.trim().toLowerCase()}.${domain.trim().toLowerCase()}`
      : domain.trim().toLowerCase()
    : "";

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-[460px]">
        <DialogHeader>
          <DialogTitle>Link a Cloudflare domain</DialogTitle>
          <DialogDescription>
            TinyCloud creates a Cloudflare Tunnel, points a DNS record at it and routes the
            hostname to the web app. Domains in the same Cloudflare account share one tunnel.
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="link-domain">Domain</Label>
            <Input
              id="link-domain"
              type="text"
              placeholder="example.com"
              autoComplete="off"
              spellCheck={false}
              value={domain}
              onChange={(e) => setDomain(e.target.value)}
              disabled={linking}
            />
            <p className="text-xs text-muted-foreground">
              The zone must already be active in Cloudflare.
            </p>
          </div>

          <div className="space-y-2">
            <Label htmlFor="link-subdomain">Subdomain</Label>
            <Input
              id="link-subdomain"
              type="text"
              placeholder="cloud"
              autoComplete="off"
              spellCheck={false}
              value={subdomain}
              onChange={(e) => setSubdomain(e.target.value)}
              disabled={linking}
            />
            <p className="text-xs text-muted-foreground">
              One label. Leave empty to use the apex domain. Multi-level subdomains need a
              paid Cloudflare Advanced Certificate.
            </p>
          </div>

          {hostname && (
            <div className="flex items-center gap-2 rounded-md bg-muted px-3 py-2 text-xs text-muted-foreground">
              <Cloud className="h-4 w-4 shrink-0" />
              <span className="truncate">
                TinyCloud will be available at{" "}
                <span className="font-medium text-foreground">{hostname}</span>
              </span>
            </div>
          )}

          <div className="space-y-2">
            <Label htmlFor="link-token">Cloudflare API token</Label>
            <div className="relative">
              <Key className="pointer-events-none absolute left-2.5 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
              <Input
                id="link-token"
                type="password"
                placeholder="Leave empty to reuse a stored token"
                autoComplete="off"
                value={apiToken}
                onChange={(e) => setApiToken(e.target.value)}
                disabled={linking}
                className="pl-8"
              />
            </div>
            <p className="flex items-start gap-1.5 text-xs text-muted-foreground">
              <InfoCircle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
              <span>
                Needs <span className="font-medium text-foreground">Zone Read</span>,{" "}
                <span className="font-medium text-foreground">DNS Edit</span>,{" "}
                <span className="font-medium text-foreground">Cloudflare Tunnel Edit</span> and{" "}
                <span className="font-medium text-foreground">Analytics Read</span>. The token is
                encrypted at rest and never shown again.
              </span>
            </p>
          </div>

          {formError && (
            <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
              {formError}
            </div>
          )}

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => handleOpenChange(false)}
              disabled={linking}
            >
              Cancel
            </Button>
            <Button type="submit" disabled={linking}>
              {linking ? (
                <>
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                  Linking...
                </>
              ) : (
                "Link domain"
              )}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
