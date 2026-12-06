"use client";

import { useRouter } from "next/navigation";
import { Card } from "@/components/ui/card";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { ProjectStatus, ServiceChip } from "@/components/status/status";
import { timeAgo } from "@/lib/format";
import { cn } from "@/lib/utils";
import type { Project, ProjectCardData } from "@/lib/api";
import { MoreVert, Trash, UserPlus } from "iconoir-react";

type Props = {
  project: ProjectCardData;
  view: "grid" | "list";
  isAdmin: boolean;
  onAddMember: (p: Project) => void;
  onDelete: (p: Project) => void;
};

const MAX_CHIPS = 6;

function initials(name: string) {
  const parts = name.trim().split(/[\s_-]+/).filter(Boolean);
  if (parts.length >= 2) return (parts[0][0] + parts[1][0]).toUpperCase();
  return name.trim().slice(0, 2).toUpperCase() || "?";
}

export function ProjectCard({ project, view, isAdmin, onAddMember, onDelete }: Props) {
  const router = useRouter();
  const description = (project.description ?? "").trim();
  const canManageMembers = isAdmin || project.my_role === "owner";
  const href = `/projects/${project.id}`;
  const services = project.services;
  const shown = services.slice(0, MAX_CHIPS);
  const extra = services.length - shown.length;
  const activity = project.last_deployment?.created_at ?? project.created_at;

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

  const avatar = (
    <div className="flex h-11 w-11 shrink-0 items-center justify-center rounded-md border border-border bg-background text-sm font-semibold">
      {initials(project.name)}
    </div>
  );

  const chips = (
    <div className="flex flex-wrap gap-1.5">
      {shown.map((service) => (
        <ServiceChip key={service.name} name={service.name} state={service.state} />
      ))}
      {extra > 0 && (
        <span className="inline-flex items-center rounded-md border border-border px-2 py-1 text-xs text-muted-foreground">
          +{extra}
        </span>
      )}
    </div>
  );

  const footer = (
    <div className="flex items-center gap-4 font-mono text-[11px] uppercase tracking-wider text-muted-foreground">
      <span>
        {services.length} service{services.length === 1 ? "" : "s"}
      </span>
      <span>
        {project.member_count} member{project.member_count === 1 ? "" : "s"}
      </span>
      <span className="ml-auto normal-case tracking-normal">{timeAgo(activity)}</span>
    </div>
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
      <Card
        onClick={open}
        onKeyDown={keyOpen}
        role="link"
        tabIndex={0}
        className="cursor-pointer flex-row items-center gap-4 border-border bg-card px-4 py-3 transition-colors hover:border-foreground/20"
      >
        {avatar}
        <div className="min-w-0 flex-1">
          <p className="truncate text-sm font-semibold">{project.name}</p>
          <p className="truncate text-xs text-muted-foreground">{description || project.slug}</p>
        </div>
        <div className="hidden min-w-0 flex-[1.4] md:block">{chips}</div>
        <ProjectStatus status={project.status} className="hidden sm:inline-flex" />
        <span className="hidden w-20 text-right text-xs text-muted-foreground lg:block">{timeAgo(activity)}</span>
        {menu}
      </Card>
    );
  }

  return (
    <Card
      onClick={open}
      onKeyDown={keyOpen}
      role="link"
      tabIndex={0}
      className={cn(
        "group relative cursor-pointer gap-4 overflow-hidden border-border bg-card p-4 transition-colors hover:border-foreground/20",
        project.status === "paused" && "opacity-80",
      )}
    >
      <div className="flex items-start gap-3">
        {avatar}
        <div className="min-w-0 flex-1">
          <div className="flex items-start justify-between gap-2">
            <p className="truncate text-[15px] font-semibold leading-tight">{project.name}</p>
            <div className="flex shrink-0 items-center gap-1">
              <ProjectStatus status={project.status} />
              {menu}
            </div>
          </div>
          <p className="mt-1 line-clamp-2 text-sm text-muted-foreground">{description || project.slug}</p>
        </div>
      </div>
      {services.length > 0 ? chips : <p className="text-xs text-muted-foreground">No services running yet.</p>}
      <div className="border-t border-dashed border-border pt-3">{footer}</div>
    </Card>
  );
}
