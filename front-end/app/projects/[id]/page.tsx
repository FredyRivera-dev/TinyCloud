"use client";

import Link from "next/link";
import { InstancesTable } from "@/components/projects/InstancesTable";
import { ProjectActions } from "@/components/projects/ProjectActions";
import { ProjectNotices } from "@/components/projects/ProjectNotices";
import { ProjectResources } from "@/components/projects/ProjectResources";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import { DeploymentStatusLabel, ProjectStatus } from "@/components/status/status";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { shortSha, timeAgo } from "@/lib/format";
import { GitBranch, Globe, OpenNewWindow } from "iconoir-react";
import { IoLogoGithub } from "react-icons/io";

const ROLE_STYLES: Record<string, string> = {
  owner: "bg-violet-500/15 text-violet-600 dark:text-violet-400",
  member: "bg-muted text-muted-foreground",
};

function Field({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="space-y-1.5">
      <p className="text-[11px] font-medium uppercase tracking-wider text-muted-foreground">{label}</p>
      <div className="text-sm">{children}</div>
    </div>
  );
}

export default function ProjectOverviewPage() {
  const { overview } = useLoadedProject();
  const { project, source, domains, instances, current_deployment: current, last_deployment: last } = overview;
  const newer = last && last.id !== current?.id ? last : null;
  const description = project.description?.trim();

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div className="min-w-0 space-y-1.5">
          <div className="flex flex-wrap items-center gap-2.5">
            <h1 className="truncate text-2xl font-semibold tracking-tight">{project.name}</h1>
            <ProjectStatus status={overview.status} />
            <span
              className={`inline-flex rounded-md px-1.5 py-0.5 text-[11px] font-medium capitalize ${
                project.my_role
                  ? (ROLE_STYLES[project.my_role] ?? ROLE_STYLES.member)
                  : "bg-amber-500/15 text-amber-600 dark:text-amber-400"
              }`}
            >
              {project.my_role ?? "admin"}
            </span>
          </div>
          <p className="max-w-2xl text-sm text-muted-foreground">{description || "No description yet."}</p>
        </div>
        <ProjectActions />
      </div>

      <ProjectNotices />

      <Card>
        <CardHeader className="pb-3">
          <CardTitle className="text-base font-semibold tracking-tight">Production</CardTitle>
        </CardHeader>
        <CardContent className="grid gap-6 md:grid-cols-2">
          <div className="space-y-5">
            <Field label="Domains">
              {domains.length === 0 ? (
                <p className="text-muted-foreground">No domains yet. Routes appear after the first deployment.</p>
              ) : (
                <ul className="space-y-1.5">
                  {domains.map((domain) => (
                    <li key={domain.id}>
                      <a
                        href={`https://${domain.hostname}`}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex max-w-full items-center gap-1.5 hover:underline"
                      >
                        <Globe className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                        <span className="truncate">{domain.hostname}</span>
                        <OpenNewWindow className="h-3 w-3 shrink-0 text-muted-foreground" />
                      </a>
                      {domain.service && (
                        <span className="ml-1.5 text-[11px] text-muted-foreground">{domain.service}</span>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </Field>
          </div>

          <div className="space-y-5">
            <Field label="Repository">
              {source ? (
                <div className="space-y-1.5">
                  <a
                    href={`https://github.com/${source.repo}`}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex max-w-full items-center gap-1.5 hover:underline"
                  >
                    <IoLogoGithub className="h-4 w-4 shrink-0" />
                    <span className="truncate">{source.repo}</span>
                  </a>
                  <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
                    <GitBranch className="h-3.5 w-3.5" />
                    {source.branch}
                  </p>
                  {source.status !== "active" && (
                    <p className="text-xs text-amber-600 dark:text-amber-400">
                      Source needs attention ({source.status.replaceAll("_", " ")}).{" "}
                      <Link href={`/projects/${project.id}/settings`} className="underline underline-offset-2">
                        Open settings
                      </Link>
                    </p>
                  )}
                </div>
              ) : (
                <p className="text-muted-foreground">
                  No repository linked.{" "}
                  <Link href={`/projects/${project.id}/settings`} className="underline underline-offset-2">
                    Link one in settings
                  </Link>
                  .
                </p>
              )}
            </Field>
            <Field label="Current deployment">
              {current ? (
                <Link
                  href={`/projects/${project.id}/deployments/${current.id}`}
                  className="block space-y-0.5 hover:underline"
                >
                  <p className="truncate font-medium">
                    {current.commit_message || `Deployment ${shortSha(current.commit_sha)}`}
                  </p>
                  <p className="font-mono text-xs text-muted-foreground">
                    {shortSha(current.commit_sha)} · {current.branch} ·{" "}
                    <span className="font-sans">{timeAgo(current.finished_at ?? current.created_at)}</span>
                  </p>
                </Link>
              ) : (
                <p className="text-muted-foreground">Nothing deployed yet.</p>
              )}
              {newer && (
                <Link
                  href={`/projects/${project.id}/deployments/${newer.id}`}
                  className="mt-2.5 flex items-center gap-2 rounded-md border border-border bg-background/60 px-2.5 py-1.5 text-xs hover:border-foreground/20"
                >
                  <DeploymentStatusLabel status={newer.status} />
                  <span className="min-w-0 flex-1 truncate text-muted-foreground">
                    {newer.commit_message || shortSha(newer.commit_sha)}
                  </span>
                </Link>
              )}
            </Field>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="pb-3">
          <div className="flex items-center justify-between gap-3">
            <CardTitle className="text-base font-semibold tracking-tight">Instances</CardTitle>
            <span className="text-xs text-muted-foreground">
              {overview.usage.running} of {overview.usage.instances} running
            </span>
          </div>
        </CardHeader>
        <CardContent>
          <InstancesTable instances={instances} />
        </CardContent>
      </Card>

      <ProjectResources projectId={project.id} />
    </div>
  );
}
