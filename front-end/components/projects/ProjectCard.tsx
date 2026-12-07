"use client";

import { useRouter } from "next/navigation";
import { Card } from "@/components/ui/card";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { ProjectStatus } from "@/components/status/status";
import { ProjectAvatar } from "@/components/projects/ProjectAvatar";
import { shortSha, timeAgo } from "@/lib/format";
import type { Project, ProjectCardData } from "@/lib/api";
import { GitCommit, MoreVert, Trash, UserPlus } from "iconoir-react";
import { IoLogoGithub } from "react-icons/io";

type Props = {
  project: ProjectCardData;
  view: "grid" | "list";
  isAdmin: boolean;
  onAddMember: (p: Project) => void;
  onDelete: (p: Project) => void;
};

export function ProjectCard({ project, view, isAdmin, onAddMember, onDelete }: Props) {
  const router = useRouter();
  const canManageMembers = isAdmin || project.my_role === "owner";
  const href = `/projects/${project.id}`;
  const services = project.services;
  const last = project.last_deployment;
  const activity = last?.created_at ?? project.created_at;

  const menu = canManageMembers && (
    <DropdownMenu>
      <DropdownMenuTrigger
        onClick={(e) => e.stopPropagation()}
        aria-label={`Actions for ${project.name}`}
        className="flex h-8 w-8 shrink-0 items-center justify-center rounded-md text-muted-foreground outline-none hover:bg-muted hover:text-foreground"
      >
        <MoreVert className="h-4 w-4" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-48">
        <DropdownMenuItem
          onClick={(e) => {
            e.stopPropagation();
            onAddMember(project);
          }}
          className="gap-2"
        >
          <UserPlus className="h-4 w-4" />
          Add user
        </DropdownMenuItem>
        {isAdmin && (
          <DropdownMenuItem
            variant="destructive"
            onClick={(e) => {
              e.stopPropagation();
              onDelete(project);
            }}
            className="gap-2"
          >
            <Trash className="h-4 w-4" />
            Delete project
          </DropdownMenuItem>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );

  const open = () => router.push(href);
  const keyOpen = (e: React.KeyboardEvent) => {
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      open();
    }
  };

  if (view === "list") {
    return (
      <div
        onClick={open}
        onKeyDown={keyOpen}
        role="link"
        tabIndex={0}
        className="flex cursor-pointer items-center gap-4 px-2 py-3 outline-none transition-colors hover:bg-muted/30 focus-visible:bg-muted/40"
      >
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <p className="truncate text-sm font-medium">{project.name}</p>
            <ProjectStatus status={project.status} />
          </div>
          <p className="truncate text-xs text-muted-foreground">
            <span className="font-mono">{project.slug}</span>
            {last && (
              <>
                <span className="px-1.5">·</span>
                <span className="font-mono">{shortSha(last.commit_sha)}</span>
                {last.commit_message && <span> {last.commit_message}</span>}
              </>
            )}
          </p>
        </div>
        <span className="hidden w-20 text-right text-xs text-muted-foreground md:block">
          {services.length} service{services.length === 1 ? "" : "s"}
        </span>
        <span className="hidden w-16 text-right text-xs text-muted-foreground lg:block">{timeAgo(activity)}</span>
        {menu}
      </div>
    );
  }

  return (
    <Card
      onClick={open}
      onKeyDown={keyOpen}
      role="link"
      tabIndex={0}
      className="group relative cursor-pointer gap-0 overflow-hidden bg-card p-0 transition-shadow hover:ring-foreground/25"
    >
      <div className="space-y-4 p-4">
        <div className="flex items-start justify-between gap-3">
          <div className="flex min-w-0 items-center gap-3">
            <ProjectAvatar seed={project.id} />
            <div className="min-w-0 space-y-0.5">
              <p className="truncate text-sm font-medium leading-tight">{project.name}</p>
              <p className="truncate font-mono text-xs text-muted-foreground">{project.slug}</p>
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <ProjectStatus status={project.status} />
            {menu}
          </div>
        </div>

        <div className="space-y-1.5">
          {last ? (
            <>
              <p className="flex items-center gap-2 text-xs">
                <GitCommit className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                <span className="truncate">{last.commit_message || "No commit message"}</span>
              </p>
              <p className="flex items-center gap-2 text-xs text-muted-foreground">
                <IoLogoGithub className="h-3.5 w-3.5 shrink-0" />
                <span className="truncate">{last.repo_full_name || last.branch}</span>
                <span className="shrink-0">·</span>
                <span className="shrink-0">{timeAgo(last.created_at)}</span>
              </p>
            </>
          ) : (
            <p className="flex items-center gap-2 text-xs text-muted-foreground">
              <GitCommit className="h-3.5 w-3.5 shrink-0" />
              No deployments yet
            </p>
          )}
        </div>
      </div>
    </Card>
  );
}
