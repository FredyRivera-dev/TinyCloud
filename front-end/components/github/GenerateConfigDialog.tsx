"use client";

import { useEffect, useMemo, useState } from "react";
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
  commitProjectConfig,
  getProjectSourceComposePreview,
  validateProjectConfig,
  type ApiRequestError,
  type ComposePreview,
  type ComposeServicePreview,
  type ConfigValidationIssue,
  type DatabaseEngine,
} from "@/lib/api";
import {
  Copy,
  Download,
  Plus,
  RefreshDouble,
  Trash,
  WarningTriangle,
} from "iconoir-react";
import { IoLogoGithub } from "react-icons/io";

const ENGINES: DatabaseEngine[] = [
  "postgres",
  "mysql",
  "mariadb",
  "mongodb",
  "valkey",
  "redis",
];

const DOMAIN_PATTERN = /^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;
const BYTE_SIZE_PATTERN = /^([0-9]+(?:\.[0-9]+)?)\s*(B|KB|MB|GB|TB|KIB|MIB|GIB|TIB)$/i;
const SERVICE_NAME_PATTERN = /^[A-Za-z0-9][A-Za-z0-9_.-]*$/;
const EMPTY_ZONES: string[] = [];

type ServiceType = "app" | "database";
type BusyAction = "copy" | "download" | "commit" | null;

type RouteForm = {
  prefix: string;
  zone: string;
  port: string;
};

type VolumeForm = {
  name: string;
  size: string;
  backup: boolean;
  enabled: boolean;
};

type ServiceForm = {
  name: string;
  source: string;
  included: boolean;
  type: ServiceType;
  ports: number[];
  exposeEnabled: boolean;
  expose: RouteForm[];
  engine: DatabaseEngine;
  resourcesEnabled: boolean;
  cpu: string;
  memory: string;
  storage: string;
  volumes: VolumeForm[];
  warnings: string[];
};

type ConfigBuild = {
  config: Record<string, unknown>;
  errors: ConfigValidationIssue[];
  fieldErrors: Record<string, string>;
};

type Props = {
  projectId: string;
  installationId: number;
  repo: string;
  branch: string;
  canWriteContents: boolean;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCommitted: () => void;
};

function isDatabaseEngine(value: string): value is DatabaseEngine {
  return (ENGINES as string[]).includes(value);
}

function buildInitialServices(preview: ComposePreview): ServiceForm[] {
  const firstZone = normalizeZone(preview.zones?.[0] ?? "");
  return preview.services.map((service: ComposeServicePreview) => {
    const type: ServiceType = service.type === "database" ? "database" : "app";
    const detectedResources = service.resources ?? undefined;
    const resourcesEnabled =
      !!detectedResources &&
      (detectedResources.cpu !== undefined ||
        !!detectedResources.memory ||
        !!detectedResources.storage);
    const firstPort = service.ports[0];
    const exposeEnabled = type === "app" && service.ports.length > 0;
    return {
      name: service.name,
      source: service.source,
      included: service.type !== "skip",
      type,
      ports: service.ports ?? [],
      exposeEnabled,
      expose: exposeEnabled
        ? [
            {
              prefix: "",
              zone: firstZone,
              port: firstPort !== undefined ? String(firstPort) : "",
            },
          ]
        : [],
      engine:
        service.engine && isDatabaseEngine(service.engine)
          ? service.engine
          : "postgres",
      resourcesEnabled,
      cpu: detectedResources?.cpu !== undefined ? String(detectedResources.cpu) : "",
      memory: detectedResources?.memory ?? "",
      storage: detectedResources?.storage ?? "",
      volumes: (service.volumes ?? []).map((volume) => ({
        name: volume.name,
        size: volume.size,
        backup: volume.backup,
        enabled: true,
      })),
      warnings: service.warnings ?? [],
    };
  });
}

function normalizeZone(zone: string): string {
  return zone.trim().toLowerCase().replace(/\.$/, "");
}

function routeDomain(route: RouteForm): string {
  const zone = normalizeZone(route.zone);
  const prefix = route.prefix.trim().toLowerCase().replace(/^\.+|\.+$/g, "");
  if (!zone) return prefix;
  return prefix ? `${prefix}.${zone}` : zone;
}

function domainInZones(domain: string, zones: string[]): boolean {
  return zones.some((zone) => {
    const normalized = normalizeZone(zone);
    return normalized !== "" && (domain === normalized || domain.endsWith(`.${normalized}`));
  });
}

function buildConfig(
  services: ServiceForm[],
  composeFile: string,
  zones: string[],
): ConfigBuild {
  const configServices: Record<string, unknown> = {};
  const errors: ConfigValidationIssue[] = [];
  const fieldErrors: Record<string, string> = {};
  const usedDomains = new Map<string, string>();
  let includedCount = 0;

  function addError(key: string, path: string, message: string) {
    if (!fieldErrors[key]) fieldErrors[key] = message;
    errors.push({ path, message });
  }

  for (const service of services) {
    if (!service.included) continue;
    includedCount += 1;
    const servicePath = `services.${service.name}`;
    if (!SERVICE_NAME_PATTERN.test(service.name)) {
      addError(
        `service:${service.name}`,
        servicePath,
        "Service name is not valid for tinycloud.json. Rename it in the Compose file.",
      );
    }

    const entry: Record<string, unknown> = { type: service.type };

    if (service.type === "app") {
      if (service.exposeEnabled) {
        if (service.expose.length === 0) {
          addError(
            `expose:${service.name}`,
            `${servicePath}.expose`,
            "Add at least one route or turn off public exposure.",
          );
        }
        const routes: { domain: string; port: number }[] = [];
        service.expose.forEach((route, index) => {
          const domain = routeDomain(route);
          const zone = normalizeZone(route.zone);
          const portText = route.port.trim();
          const routePath = `${servicePath}.expose[${index}]`;
          let domainValid = true;
          if (!zone) {
            addError(
              `zone:${service.name}:${index}`,
              `${routePath}.domain`,
              zones.length > 0
                ? "Select a linked Cloudflare domain."
                : "No Cloudflare zones are linked. Link a zone in Domains before exposing a domain.",
            );
            domainValid = false;
          } else if (domain.length > 253 || !DOMAIN_PATTERN.test(domain)) {
            addError(
              `domain:${service.name}:${index}`,
              `${routePath}.domain`,
              "Use a lowercase subdomain or prefix such as app or api.staging.",
            );
            domainValid = false;
          } else if (usedDomains.has(domain)) {
            addError(
              `domain:${service.name}:${index}`,
              `${routePath}.domain`,
              `Domain is already used by ${usedDomains.get(domain)}.`,
            );
            domainValid = false;
          } else {
            usedDomains.set(domain, service.name);
            if (!domainInZones(domain, zones)) {
              addError(
                `domain:${service.name}:${index}`,
                `${routePath}.domain`,
                zones.length > 0
                  ? `Domain must belong to a linked Cloudflare zone: ${zones.join(", ")}.`
                  : "No Cloudflare zones are linked. Link a zone in Domains before exposing a domain.",
              );
              domainValid = false;
            }
          }

          let portValid = false;
          let portNumber = 0;
          if (!portText) {
            addError(
              `port:${service.name}:${index}`,
              `${routePath}.port`,
              "Port is required.",
            );
          } else if (!/^\d+$/.test(portText)) {
            addError(
              `port:${service.name}:${index}`,
              `${routePath}.port`,
              "Port must be an integer between 1 and 65535.",
            );
          } else {
            portNumber = Number(portText);
            if (portNumber < 1 || portNumber > 65535) {
              addError(
                `port:${service.name}:${index}`,
                `${routePath}.port`,
                "Port must be an integer between 1 and 65535.",
              );
            } else {
              portValid = true;
            }
          }

          if (domainValid && portValid) {
            routes.push({ domain, port: portNumber });
          }
        });
        if (routes.length > 0) entry.expose = routes;
      }
    } else {
      entry.engine = service.engine;
    }

    if (service.resourcesEnabled) {
      const cpuText = service.cpu.trim();
      const memory = service.memory.trim();
      const storage = service.storage.trim();
      const resources: Record<string, unknown> = {};
      let hasValue = false;
      if (cpuText) {
        const cpu = Number(cpuText);
        if (!Number.isFinite(cpu) || cpu <= 0) {
          addError(
            `cpu:${service.name}`,
            `${servicePath}.resources.cpu`,
            "CPU must be a positive number.",
          );
        } else {
          resources.cpu = cpu;
          hasValue = true;
        }
      }
      if (memory) {
        if (!BYTE_SIZE_PATTERN.test(memory)) {
          addError(
            `memory:${service.name}`,
            `${servicePath}.resources.memory`,
            "Use a size such as 512MiB or 1GiB.",
          );
        } else {
          resources.memory = memory;
          hasValue = true;
        }
      }
      if (storage) {
        if (!BYTE_SIZE_PATTERN.test(storage)) {
          addError(
            `storage:${service.name}`,
            `${servicePath}.resources.storage`,
            "Use a size such as 1GiB.",
          );
        } else {
          resources.storage = storage;
          hasValue = true;
        }
      }
      if (!cpuText && !memory && !storage) {
        addError(
          `resources:${service.name}`,
          `${servicePath}.resources`,
          "Set at least one resource limit or turn off resource limits.",
        );
      } else if (hasValue) {
        entry.resources = resources;
      }
    }

    const volumes: Record<string, { size: string; backup: boolean }> = {};
    for (const volume of service.volumes) {
      if (!volume.enabled) continue;
      const size = volume.size.trim();
      if (!size) {
        addError(
          `volume:${service.name}:${volume.name}`,
          `${servicePath}.volumes.${volume.name}.size`,
          "Volume size is required.",
        );
        continue;
      }
      if (!BYTE_SIZE_PATTERN.test(size)) {
        addError(
          `volume:${service.name}:${volume.name}`,
          `${servicePath}.volumes.${volume.name}.size`,
          "Use a size such as 1GiB or 10GiB.",
        );
        continue;
      }
      volumes[volume.name] = { size, backup: volume.backup };
    }
    if (Object.keys(volumes).length > 0) {
      entry.volumes = volumes;
    }

    configServices[service.name] = entry;
  }

  if (includedCount === 0) {
    errors.push({
      path: "services",
      message: "Include at least one service in tinycloud.json.",
    });
  }

  return {
    config: {
      version: 2,
      compose: composeFile,
      services: configServices,
    },
    errors,
    fieldErrors,
  };
}

function FieldError({ message }: { message?: string }) {
  if (!message) return null;
  return <p className="text-xs text-destructive">{message}</p>;
}

function IssueList({ issues }: { issues: ConfigValidationIssue[] }) {
  return (
    <ul className="mt-1 space-y-0.5">
      {issues.map((issue, index) => (
        <li key={`${issue.path ?? "config"}-${index}`} className="break-words">
          {issue.path && <span className="font-mono">{issue.path}: </span>}
          {issue.message}
        </li>
      ))}
    </ul>
  );
}

export function GenerateConfigDialog({
  projectId,
  installationId,
  repo,
  branch,
  canWriteContents,
  open,
  onOpenChange,
  onCommitted,
}: Props) {
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [preview, setPreview] = useState<ComposePreview | null>(null);
  const [services, setServices] = useState<ServiceForm[]>([]);
  const [showJson, setShowJson] = useState(false);
  const [busyAction, setBusyAction] = useState<BusyAction>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [statusMessage, setStatusMessage] = useState<string | null>(null);
  const [serverErrors, setServerErrors] = useState<ConfigValidationIssue[]>([]);
  const [serverWarnings, setServerWarnings] = useState<ConfigValidationIssue[]>([]);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;
    getProjectSourceComposePreview(projectId, {
      installation_id: installationId,
      repo,
      branch,
    })
      .then((data) => {
        if (cancelled) return;
        setPreview(data);
        setServices(buildInitialServices(data));
      })
      .catch((err) => {
        if (cancelled) return;
        setLoadError(
          err instanceof Error ? err.message : "Could not read the Compose file",
        );
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, projectId, installationId, repo, branch]);

  const zones = preview?.zones ?? EMPTY_ZONES;
  const zoneItems = useMemo(
    () =>
      zones
        .map((zone) => normalizeZone(zone))
        .filter((zone, index, all) => zone !== "" && all.indexOf(zone) === index)
        .map((zone) => ({ value: zone, label: zone })),
    [zones],
  );
  const defaultZone = zoneItems[0]?.value ?? "";
  const composeFile = preview?.compose_file ?? "";
  const validation = useMemo(
    () => buildConfig(services, composeFile, zones),
    [services, composeFile, zones],
  );
  const configJson = useMemo(
    () => `${JSON.stringify(validation.config, null, 2)}\n`,
    [validation.config],
  );

  function clearActionState() {
    setActionError(null);
    setStatusMessage(null);
    setServerErrors([]);
    setServerWarnings([]);
  }

  function updateService(name: string, updater: (service: ServiceForm) => ServiceForm) {
    setServices((current) =>
      current.map((service) => (service.name === name ? updater(service) : service)),
    );
    clearActionState();
  }

  function handleOpenChange(next: boolean) {
    if (!next && busyAction) return;
    onOpenChange(next);
  }

  function applyActionError(err: unknown) {
    const apiError = err as ApiRequestError;
    setActionError(err instanceof Error ? err.message : "Request failed");
    if (Array.isArray(apiError?.errors)) {
      setServerErrors(apiError.errors);
    }
    if (Array.isArray(apiError?.warnings)) {
      setServerWarnings(apiError.warnings);
    }
  }

  async function validateBeforeAction(): Promise<boolean> {
    setActionError(null);
    setStatusMessage(null);
    setServerErrors([]);
    setServerWarnings([]);
    if (validation.errors.length > 0) {
      setActionError("Fix the validation issues above before continuing.");
      return false;
    }
    const result = await validateProjectConfig(projectId, {
      installation_id: installationId,
      repo,
      branch,
      config: validation.config,
    });
    setServerErrors(result.errors ?? []);
    setServerWarnings(result.warnings ?? []);
    if (!result.valid || (result.errors?.length ?? 0) > 0) {
      setActionError("Server validation failed. Fix the issues and try again.");
      return false;
    }
    return true;
  }

  async function handleCopy() {
    if (busyAction) return;
    setBusyAction("copy");
    try {
      if (!(await validateBeforeAction())) return;
      if (!navigator.clipboard?.writeText) {
        throw new Error(
          "Clipboard is not available in this browser. Use Download tinycloud.json instead.",
        );
      }
      await navigator.clipboard.writeText(configJson);
      setStatusMessage("tinycloud.json copied to the clipboard.");
    } catch (err) {
      applyActionError(err);
    } finally {
      setBusyAction(null);
    }
  }

  async function handleDownload() {
    if (busyAction) return;
    setBusyAction("download");
    try {
      if (!(await validateBeforeAction())) return;
      const blob = new Blob([configJson], { type: "application/json" });
      const url = URL.createObjectURL(blob);
      const link = document.createElement("a");
      link.href = url;
      link.download = "tinycloud.json";
      document.body.appendChild(link);
      link.click();
      link.remove();
      URL.revokeObjectURL(url);
      setStatusMessage("tinycloud.json downloaded.");
    } catch (err) {
      applyActionError(err);
    } finally {
      setBusyAction(null);
    }
  }

  async function handleCommit() {
    if (busyAction) return;
    setBusyAction("commit");
    try {
      if (!(await validateBeforeAction())) return;
      const result = await commitProjectConfig(projectId, {
        installation_id: installationId,
        repo,
        branch,
        config: validation.config,
      });
      setStatusMessage(
        `tinycloud.json committed to ${branch} (${result.commit_sha.slice(0, 7)}).`,
      );
      onCommitted();
    } catch (err) {
      applyActionError(err);
    } finally {
      setBusyAction(null);
    }
  }

  const hasConfigErrors = validation.errors.length > 0;

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent
        className="max-h-[90vh] overflow-y-auto sm:max-w-[920px]"
        showCloseButton={!busyAction}
      >
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <IoLogoGithub className="h-4 w-4" />
            Generate tinycloud.json
          </DialogTitle>
          <DialogDescription>
            Review the services detected from your Compose file, adjust the TinyCloud policy and
            validate the JSON before copying, downloading or committing it.
          </DialogDescription>
        </DialogHeader>

        {loading ? (
          <div className="space-y-3">
            <Skeleton className="h-16 w-full" />
            <Skeleton className="h-36 w-full" />
            <Skeleton className="h-36 w-full" />
          </div>
        ) : loadError ? (
          <div className="flex items-start gap-2 rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
            <WarningTriangle className="mt-0.5 h-4 w-4 shrink-0" />
            <div className="space-y-1">
              <p className="font-medium">Could not generate tinycloud.json</p>
              <p>{loadError}</p>
            </div>
          </div>
        ) : preview ? (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 rounded-lg border border-border bg-muted/20 px-3 py-2 text-xs">
              <span>
                <span className="text-muted-foreground">Repository </span>
                <span className="font-mono text-foreground">
                  {preview.repo || repo}
                </span>
              </span>
              <span>
                <span className="text-muted-foreground">Branch </span>
                <span className="font-mono text-foreground">{preview.branch || branch}</span>
              </span>
              <span>
                <span className="text-muted-foreground">Compose file </span>
                <span className="font-mono text-foreground">{preview.compose_file}</span>
              </span>
            </div>

            {preview.warnings.length > 0 && (
              <div className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
                <p className="flex items-center gap-1.5 font-medium">
                  <WarningTriangle className="h-3.5 w-3.5 shrink-0" />
                  Compose warnings
                </p>
                <ul className="mt-1 list-disc space-y-0.5 pl-4">
                  {preview.warnings.map((warning) => (
                    <li key={warning} className="break-words">
                      {warning}
                    </li>
                  ))}
                </ul>
              </div>
            )}

            {!canWriteContents && (
              <div className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
                The GitHub App has read-only Contents permission. Copy or download tinycloud.json
                and commit it manually, or update the App permission to Read and write in GitHub.
              </div>
            )}

            {services.length === 0 ? (
              <div className="rounded-md border border-border bg-muted/20 px-3 py-3 text-sm text-muted-foreground">
                No services were found in {preview.compose_file}.
              </div>
            ) : (
              <div className="space-y-3">
                {services.map((service, serviceIndex) => {
                  const fieldError = (key: string) => validation.fieldErrors[key];
                  const typeItems = [
                    { value: "app", label: "app" },
                    { value: "database", label: "database" },
                  ];
                  const engineItems = ENGINES.map((engine) => ({
                    value: engine,
                    label: engine,
                  }));
                  const includeId = `generate-config-include-${serviceIndex}`;
                  const exposeId = `generate-config-expose-${serviceIndex}`;
                  const resourcesId = `generate-config-resources-${serviceIndex}`;
                  return (
                    <div
                      key={service.name}
                      className={cn(
                        "rounded-lg border border-border",
                        !service.included && "bg-muted/20",
                      )}
                    >
                      <div className="flex flex-wrap items-start justify-between gap-3 px-3 py-2.5">
                        <div className="flex min-w-0 items-start gap-2.5">
                          <input
                            id={includeId}
                            type="checkbox"
                            checked={service.included}
                            onChange={(event) => {
                              const included = event.target.checked;
                              updateService(service.name, (current) => ({
                                ...current,
                                included,
                              }));
                            }}
                            disabled={busyAction !== null}
                            className="mt-0.5 size-4 shrink-0 accent-primary"
                          />
                          <div className="min-w-0 space-y-0.5">
                            <Label
                              htmlFor={includeId}
                              className="font-mono text-sm font-medium"
                            >
                              {service.name}
                            </Label>
                            <p className="break-all text-xs text-muted-foreground">
                              {service.source}
                            </p>
                            <FieldError message={fieldError(`service:${service.name}`)} />
                          </div>
                        </div>
                        {service.included && (
                          <div className="flex items-center gap-1.5">
                            <Label
                              htmlFor={`generate-config-type-${serviceIndex}`}
                              className="text-xs text-muted-foreground"
                            >
                              Type
                            </Label>
                            <Select
                              items={typeItems}
                              value={service.type}
                              onValueChange={(value) => {
                                if (value !== "app" && value !== "database") return;
                                updateService(service.name, (current) => ({
                                  ...current,
                                  type: value,
                                  exposeEnabled:
                                    value === "app" ? current.exposeEnabled : false,
                                }));
                              }}
                              disabled={busyAction !== null}
                            >
                              <SelectTrigger
                                id={`generate-config-type-${serviceIndex}`}
                                className="h-8 w-[130px] text-xs"
                              >
                                <SelectValue />
                              </SelectTrigger>
                              <SelectContent>
                                {typeItems.map((item) => (
                                  <SelectItem key={item.value} value={item.value}>
                                    {item.label}
                                  </SelectItem>
                                ))}
                              </SelectContent>
                            </Select>
                          </div>
                        )}
                      </div>

                      {service.included && (
                        <div className="space-y-3 border-t border-border px-3 py-3">
                          {service.type === "app" ? (
                            <div className="space-y-2">
                              <label
                                htmlFor={exposeId}
                                className="flex items-center gap-2 text-sm"
                              >
                                <input
                                  id={exposeId}
                                  type="checkbox"
                                  checked={service.exposeEnabled}
                                  onChange={(event) => {
                                    const enabled = event.target.checked;
                                    updateService(service.name, (current) => {
                                      const expose =
                                        enabled && current.expose.length === 0
                                          ? [
                                              {
                                                prefix: "",
                                                zone: defaultZone,
                                                port:
                                                  current.ports[0] !== undefined
                                                    ? String(current.ports[0])
                                                    : "",
                                              },
                                            ]
                                          : current.expose;
                                      return {
                                        ...current,
                                        exposeEnabled: enabled,
                                        expose,
                                      };
                                    });
                                  }}
                                  disabled={busyAction !== null}
                                  className="size-4 accent-primary"
                                />
                                Expose on public domains
                              </label>
                              <FieldError message={fieldError(`expose:${service.name}`)} />
                              {service.exposeEnabled && (
                                <div className="space-y-2 rounded-md border border-border bg-muted/10 p-2.5">
                                  <p className="text-xs text-muted-foreground">
                                    {zones.length > 0
                                      ? "Select a linked Cloudflare domain and enter the subdomain or prefix. Leave the prefix empty to use the root domain."
                                      : "No Cloudflare zones are linked. Link a zone in Domains before adding public routes."}
                                  </p>
                                  <div className="hidden gap-2 px-1 text-[11px] text-muted-foreground sm:grid sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_100px_auto]">
                                    <span>Subdomain or prefix</span>
                                    <span>Linked domain</span>
                                    <span>Port</span>
                                    <span />
                                  </div>
                                  {service.expose.map((route, routeIndex) => {
                                    const portPlaceholder =
                                      service.ports.length > 0
                                        ? service.ports.join(", ")
                                        : "3000";
                                    const domainError = fieldError(
                                      `domain:${service.name}:${routeIndex}`,
                                    );
                                    const zoneError = fieldError(
                                      `zone:${service.name}:${routeIndex}`,
                                    );
                                    const portError = fieldError(
                                      `port:${service.name}:${routeIndex}`,
                                    );
                                    const domain = routeDomain(route);
                                    return (
                                      <div key={routeIndex} className="space-y-1">
                                        <div className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_100px_auto] sm:items-start">
                                          <div className="space-y-1">
                                            <Input
                                              value={route.prefix}
                                              onChange={(event) => {
                                                const value = event.target.value.toLowerCase();
                                                updateService(service.name, (current) => ({
                                                  ...current,
                                                  expose: current.expose.map((entry, index) =>
                                                    index === routeIndex
                                                      ? { ...entry, prefix: value }
                                                      : entry,
                                                  ),
                                                }));
                                              }}
                                              placeholder="app"
                                              aria-label={`Subdomain or prefix for route ${routeIndex + 1} on ${service.name}`}
                                              disabled={busyAction !== null}
                                              aria-invalid={!!domainError}
                                              className="h-8 font-mono text-xs"
                                            />
                                            <FieldError message={domainError} />
                                          </div>
                                          <div className="space-y-1">
                                            <Select
                                              items={zoneItems}
                                              value={route.zone}
                                              onValueChange={(value) => {
                                                const zone = value ?? "";
                                                updateService(service.name, (current) => ({
                                                  ...current,
                                                  expose: current.expose.map((entry, index) =>
                                                    index === routeIndex
                                                      ? { ...entry, zone }
                                                      : entry,
                                                  ),
                                                }));
                                              }}
                                              disabled={
                                                busyAction !== null || zoneItems.length === 0
                                              }
                                            >
                                              <SelectTrigger
                                                aria-label={`Linked domain for route ${routeIndex + 1} on ${service.name}`}
                                                className="h-8 w-full text-xs"
                                                aria-invalid={!!zoneError}
                                              >
                                                <SelectValue placeholder="Linked domain" />
                                              </SelectTrigger>
                                              <SelectContent>
                                                {zoneItems.map((item) => (
                                                  <SelectItem key={item.value} value={item.value}>
                                                    {item.label}
                                                  </SelectItem>
                                                ))}
                                              </SelectContent>
                                            </Select>
                                            <FieldError message={zoneError} />
                                          </div>
                                          <div className="space-y-1">
                                            <Input
                                              value={route.port}
                                              onChange={(event) => {
                                                const value = event.target.value;
                                                updateService(service.name, (current) => ({
                                                  ...current,
                                                  expose: current.expose.map((entry, index) =>
                                                    index === routeIndex
                                                      ? { ...entry, port: value }
                                                      : entry,
                                                  ),
                                                }));
                                              }}
                                              placeholder={portPlaceholder}
                                              aria-label={`Container port for route ${routeIndex + 1} on ${service.name}`}
                                              inputMode="numeric"
                                              disabled={busyAction !== null}
                                              aria-invalid={!!portError}
                                              className="h-8 font-mono text-xs"
                                            />
                                            <FieldError message={portError} />
                                          </div>
                                          <Button
                                            type="button"
                                            variant="ghost"
                                            size="icon-sm"
                                            onClick={() =>
                                              updateService(service.name, (current) => {
                                                const expose = current.expose.filter(
                                                  (_, index) => index !== routeIndex,
                                                );
                                                return {
                                                  ...current,
                                                  expose,
                                                  exposeEnabled:
                                                    expose.length > 0
                                                      ? current.exposeEnabled
                                                      : false,
                                                };
                                              })
                                            }
                                            disabled={busyAction !== null}
                                            aria-label={`Remove route ${routeIndex + 1} from ${service.name}`}
                                            title="Remove route"
                                          >
                                            <Trash className="h-4 w-4" />
                                          </Button>
                                        </div>
                                        {!domainError && !zoneError && (
                                          <p className="text-[11px] text-muted-foreground">
                                            Hostname:{" "}
                                            <span className="font-mono text-foreground">
                                              {domain}
                                            </span>
                                            {!route.prefix.trim() && " (root domain)"}
                                          </p>
                                        )}
                                      </div>
                                    );
                                  })}
                                  <Button
                                    type="button"
                                    variant="outline"
                                    size="sm"
                                    className="gap-1.5"
                                    onClick={() =>
                                      updateService(service.name, (current) => ({
                                        ...current,
                                        expose: [
                                          ...current.expose,
                                          {
                                            prefix: "",
                                            zone: defaultZone,
                                            port:
                                              current.ports[0] !== undefined
                                                ? String(current.ports[0])
                                                : "",
                                          },
                                        ],
                                      }))
                                    }
                                    disabled={busyAction !== null || zoneItems.length === 0}
                                  >
                                    <Plus className="h-3.5 w-3.5" />
                                    Add domain
                                  </Button>
                                </div>
                              )}
                            </div>
                          ) : (
                            <div className="space-y-1.5 sm:max-w-xs">
                              <Label
                                htmlFor={`generate-config-engine-${serviceIndex}`}
                                className="text-xs text-muted-foreground"
                              >
                                Engine
                              </Label>
                              <Select
                                items={engineItems}
                                value={service.engine}
                                onValueChange={(value) => {
                                  if (!value || !isDatabaseEngine(value)) return;
                                  updateService(service.name, (current) => ({
                                    ...current,
                                    engine: value,
                                  }));
                                }}
                                disabled={busyAction !== null}
                              >
                                <SelectTrigger
                                  id={`generate-config-engine-${serviceIndex}`}
                                  className="h-8 w-full text-xs"
                                >
                                  <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                  {engineItems.map((item) => (
                                    <SelectItem key={item.value} value={item.value}>
                                      {item.label}
                                    </SelectItem>
                                  ))}
                                </SelectContent>
                              </Select>
                              <p className="text-xs text-muted-foreground">
                                Database services are internal and cannot be exposed publicly.
                              </p>
                            </div>
                          )}

                          <div className="space-y-2 rounded-md border border-border p-2.5">
                            <label
                              htmlFor={resourcesId}
                              className="flex items-center gap-2 text-sm font-medium"
                            >
                              <input
                                id={resourcesId}
                                type="checkbox"
                                checked={service.resourcesEnabled}
                                onChange={(event) => {
                                  const enabled = event.target.checked;
                                  updateService(service.name, (current) => ({
                                    ...current,
                                    resourcesEnabled: enabled,
                                  }));
                                }}
                                disabled={busyAction !== null}
                                className="size-4 accent-primary"
                              />
                              Resource limits
                            </label>
                            {service.resourcesEnabled && (
                              <>
                                <div className="grid gap-2 sm:grid-cols-3">
                                  <div className="space-y-1">
                                    <Label
                                      htmlFor={`generate-config-cpu-${serviceIndex}`}
                                      className="text-xs text-muted-foreground"
                                    >
                                      CPU
                                    </Label>
                                    <Input
                                      id={`generate-config-cpu-${serviceIndex}`}
                                      value={service.cpu}
                                      onChange={(event) => {
                                        const value = event.target.value;
                                        updateService(service.name, (current) => ({
                                          ...current,
                                          cpu: value,
                                        }));
                                      }}
                                      placeholder="0.5"
                                      disabled={busyAction !== null}
                                      aria-invalid={!!fieldError(`cpu:${service.name}`)}
                                      className="h-8 text-xs"
                                    />
                                    <FieldError message={fieldError(`cpu:${service.name}`)} />
                                  </div>
                                  <div className="space-y-1">
                                    <Label
                                      htmlFor={`generate-config-memory-${serviceIndex}`}
                                      className="text-xs text-muted-foreground"
                                    >
                                      Memory
                                    </Label>
                                    <Input
                                      id={`generate-config-memory-${serviceIndex}`}
                                      value={service.memory}
                                      onChange={(event) => {
                                        const value = event.target.value;
                                        updateService(service.name, (current) => ({
                                          ...current,
                                          memory: value,
                                        }));
                                      }}
                                      placeholder="512MiB"
                                      disabled={busyAction !== null}
                                      aria-invalid={!!fieldError(`memory:${service.name}`)}
                                      className="h-8 text-xs"
                                    />
                                    <FieldError
                                      message={fieldError(`memory:${service.name}`)}
                                    />
                                  </div>
                                  <div className="space-y-1">
                                    <Label
                                      htmlFor={`generate-config-storage-${serviceIndex}`}
                                      className="text-xs text-muted-foreground"
                                    >
                                      Storage
                                    </Label>
                                    <Input
                                      id={`generate-config-storage-${serviceIndex}`}
                                      value={service.storage}
                                      onChange={(event) => {
                                        const value = event.target.value;
                                        updateService(service.name, (current) => ({
                                          ...current,
                                          storage: value,
                                        }));
                                      }}
                                      placeholder="1GiB"
                                      disabled={busyAction !== null}
                                      aria-invalid={!!fieldError(`storage:${service.name}`)}
                                      className="h-8 text-xs"
                                    />
                                    <FieldError
                                      message={fieldError(`storage:${service.name}`)}
                                    />
                                  </div>
                                </div>
                                <FieldError
                                  message={fieldError(`resources:${service.name}`)}
                                />
                              </>
                            )}
                          </div>

                          {service.volumes.length > 0 && (
                            <div className="space-y-2 rounded-md border border-border p-2.5">
                              <p className="text-sm font-medium">Named volumes</p>
                              {service.volumes.map((volume, volumeIndex) => {
                                const volumeKey = `volume:${service.name}:${volume.name}`;
                                const volumeId = `generate-config-volume-${serviceIndex}-${volumeIndex}`;
                                const volumeError = fieldError(volumeKey);
                                return (
                                  <div
                                    key={volume.name}
                                    className="grid gap-2 sm:grid-cols-[auto_minmax(0,1fr)_130px_auto] sm:items-start"
                                  >
                                    <input
                                      id={volumeId}
                                      type="checkbox"
                                      checked={volume.enabled}
                                      onChange={(event) => {
                                        const enabled = event.target.checked;
                                        updateService(service.name, (current) => ({
                                          ...current,
                                          volumes: current.volumes.map((entry, index) =>
                                            index === volumeIndex
                                              ? { ...entry, enabled }
                                              : entry,
                                          ),
                                        }));
                                      }}
                                      disabled={busyAction !== null}
                                      className="mt-1.5 size-4 accent-primary"
                                    />
                                    <div className="space-y-0.5">
                                      <Label
                                        htmlFor={volumeId}
                                        className="font-mono text-xs font-medium"
                                      >
                                        {volume.name}
                                      </Label>
                                      {!volume.enabled && (
                                        <p className="text-[11px] text-muted-foreground">
                                          No size or backup policy will be written.
                                        </p>
                                      )}
                                    </div>
                                    <div className="space-y-1">
                                      <Input
                                        value={volume.size}
                                        onChange={(event) => {
                                          const value = event.target.value;
                                          updateService(service.name, (current) => ({
                                            ...current,
                                            volumes: current.volumes.map((entry, index) =>
                                              index === volumeIndex
                                                ? { ...entry, size: value }
                                                : entry,
                                            ),
                                          }));
                                        }}
                                        placeholder="1GiB"
                                        disabled={busyAction !== null || !volume.enabled}
                                        aria-invalid={volume.enabled && !!volumeError}
                                        className="h-8 text-xs"
                                      />
                                      <FieldError
                                        message={volume.enabled ? volumeError : undefined}
                                      />
                                    </div>
                                    <label className="flex items-center gap-1.5 pt-1.5 text-xs">
                                      <input
                                        type="checkbox"
                                        checked={volume.backup}
                                        onChange={(event) => {
                                          const backup = event.target.checked;
                                          updateService(service.name, (current) => ({
                                            ...current,
                                            volumes: current.volumes.map((entry, index) =>
                                              index === volumeIndex
                                                ? { ...entry, backup }
                                                : entry,
                                            ),
                                          }));
                                        }}
                                        disabled={busyAction !== null || !volume.enabled}
                                        className="size-3.5 accent-primary"
                                      />
                                      Backup
                                    </label>
                                  </div>
                                );
                              })}
                            </div>
                          )}
                        </div>
                      )}

                      {service.warnings.length > 0 && (
                        <div
                          className={cn(
                            "space-y-1 px-3 pb-3 text-xs text-amber-700 dark:text-amber-300",
                            service.included && "border-t border-border pt-3",
                          )}
                        >
                          {service.warnings.map((warning) => (
                            <p key={warning} className="flex items-start gap-1.5">
                              <WarningTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                              <span className="break-words">{warning}</span>
                            </p>
                          ))}
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}

            {hasConfigErrors && (
              <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive">
                <p className="font-medium">Fix these issues before generating tinycloud.json:</p>
                <IssueList issues={validation.errors} />
              </div>
            )}

            {serverErrors.length > 0 && (
              <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-xs text-destructive">
                <p className="font-medium">Server validation failed:</p>
                <IssueList issues={serverErrors} />
              </div>
            )}

            {serverWarnings.length > 0 && (
              <div className="rounded-md border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-700 dark:text-amber-300">
                <p className="font-medium">Validation warnings</p>
                <IssueList issues={serverWarnings} />
              </div>
            )}

            {actionError && (
              <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">
                {actionError}
              </div>
            )}

            {statusMessage && (
              <div className="rounded-md border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-sm text-emerald-700 dark:text-emerald-300">
                {statusMessage}
              </div>
            )}

            <div className="rounded-lg border border-border">
              <button
                type="button"
                onClick={() => setShowJson((current) => !current)}
                className="flex w-full items-center justify-between px-3 py-2 text-left text-sm font-medium hover:bg-muted/30"
                aria-expanded={showJson}
              >
                <span>JSON preview</span>
                <span className="text-xs text-muted-foreground">
                  {showJson ? "Hide" : "Show"}
                </span>
              </button>
              {showJson && (
                <div className="border-t border-border p-3">
                  <pre className="max-h-72 overflow-auto rounded-md bg-muted/40 p-3 font-mono text-xs">
                    {configJson}
                  </pre>
                </div>
              )}
            </div>
          </div>
        ) : null}

        <DialogFooter className="sm:flex-wrap">
          <Button
            type="button"
            variant="outline"
            onClick={() => handleOpenChange(false)}
            disabled={busyAction !== null}
          >
            Cancel
          </Button>
          {preview && !loading && !loadError && (
            <>
              <Button
                type="button"
                variant="outline"
                onClick={handleCopy}
                disabled={busyAction !== null}
                className="gap-1.5"
              >
                {busyAction === "copy" ? (
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                ) : (
                  <Copy className="h-4 w-4" />
                )}
                Copy JSON
              </Button>
              <Button
                type="button"
                variant="outline"
                onClick={handleDownload}
                disabled={busyAction !== null}
                className="gap-1.5"
              >
                {busyAction === "download" ? (
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                ) : (
                  <Download className="h-4 w-4" />
                )}
                Download tinycloud.json
              </Button>
              {canWriteContents && (
                <Button
                  type="button"
                  onClick={handleCommit}
                  disabled={busyAction !== null}
                  className="gap-1.5"
                >
                  {busyAction === "commit" ? (
                    <RefreshDouble className="h-4 w-4 animate-spin" />
                  ) : (
                    <IoLogoGithub className="h-4 w-4" />
                  )}
                  {busyAction === "commit"
                    ? "Committing..."
                    : "Commit and link repository"}
                </Button>
              )}
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
