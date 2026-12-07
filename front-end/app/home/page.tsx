"use client";

import { useEffect, useMemo, useState } from "react";
import { useRouter } from "next/navigation";
import dynamic from "next/dynamic";
import { useAuthStore } from "@/lib/auth-store";
import { useHomeOverview } from "@/hooks/useHomeOverview";
import { AppSidebar } from "@/components/layout/AppSidebar";
import { AppHeader } from "@/components/layout/AppHeader";
import { KpiStrip } from "@/components/home/KpiStrip";
import { RecentDeployments } from "@/components/home/RecentDeployments";
import { ProjectCard } from "@/components/projects/ProjectCard";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import type { DerivedStatus, Project, ProjectCardData } from "@/lib/api";
import { cn } from "@/lib/utils";
import { Search, ViewGrid, List, RefreshDouble, Plus } from "iconoir-react";

const CreateProjectDialog = dynamic(
  () => import("@/components/projects/CreateProjectDialog").then((m) => m.CreateProjectDialog),
  { ssr: false },
);
const AddMemberDialog = dynamic(
  () => import("@/components/projects/AddMemberDialog").then((m) => m.AddMemberDialog),
  { ssr: false },
);
const DeleteProjectDialog = dynamic(
  () => import("@/components/projects/DeleteProjectDialog").then((m) => m.DeleteProjectDialog),
  { ssr: false },
);

type Filter = "all" | "deploying" | "failing" | "paused";

const FILTERS: { id: Filter; label: string; statuses: DerivedStatus[] | null }[] = [
  { id: "all", label: "All", statuses: null },
  { id: "deploying", label: "Deploying", statuses: ["deploying", "starting", "needs_confirmation"] },
  { id: "failing", label: "Failing", statuses: ["failed", "degraded"] },
  { id: "paused", label: "Paused", statuses: ["paused"] },
];

export default function HomePage() {
  const router = useRouter();
  const token = useAuthStore((s) => s.token);
  const role = useAuthStore((s) => s.role);
  const { data, loading, error, refresh } = useHomeOverview(token);

  const [createOpen, setCreateOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<Project | null>(null);
  const [addMemberTarget, setAddMemberTarget] = useState<Project | null>(null);
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<Filter>("all");
  const [view, setView] = useState<"grid" | "list">("grid");

  useEffect(() => {
    if (token === null) {
      const timer = setTimeout(() => {
        if (!useAuthStore.getState().token) router.replace("/login");
      }, 100);
      return () => clearTimeout(timer);
    }
    if (!token) router.replace("/login");
  }, [token, router]);

  const isAdmin = role === "admin";
  const projects: ProjectCardData[] = useMemo(() => data?.projects ?? [], [data]);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    const statuses = FILTERS.find((f) => f.id === filter)?.statuses ?? null;
    return projects.filter((p) => {
      if (statuses && !statuses.includes(p.status)) return false;
      if (!q) return true;
      return (
        p.name.toLowerCase().includes(q) ||
        p.slug.toLowerCase().includes(q) ||
        (p.description ?? "").toLowerCase().includes(q)
      );
    });
  }, [projects, search, filter]);

  const countFor = (id: Filter) => {
    const statuses = FILTERS.find((f) => f.id === id)?.statuses ?? null;
    return statuses ? projects.filter((p) => statuses.includes(p.status)).length : projects.length;
  };

  if (token === null && loading) {
    return (
      <div className="flex min-h-screen items-center justify-center bg-background">
        <RefreshDouble className="h-6 w-6 animate-spin" />
      </div>
    );
  }

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <AppSidebar active="projects" />
      <div className="flex min-h-screen min-w-0 flex-1 flex-col">
        <AppHeader title="Overview" description="Projects and recent deployments." showCreateProject={isAdmin} onCreateProject={() => setCreateOpen(true)} />
        <main className="flex-1 bg-background">
          <div className="mx-auto w-full max-w-6xl space-y-10 px-4 py-8 lg:px-6">
            {data ? <KpiStrip data={data} /> : <Skeleton className="h-10 w-full" />}

            <section className="space-y-4">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex items-baseline gap-2">
                  <h2 className="text-sm font-medium">Projects</h2>
                  {data && (
                    <span className="text-xs text-muted-foreground">
                      {filtered.length === projects.length ? projects.length : `${filtered.length} of ${projects.length}`}
                    </span>
                  )}
                </div>
                <div className="flex items-center gap-2">
                  <div className="relative w-full sm:w-[220px]">
                    <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
                    <Input
                      placeholder="Search projects"
                      value={search}
                      onChange={(e) => setSearch(e.target.value)}
                      className="h-8 bg-transparent pl-8 text-xs"
                    />
                  </div>
                  <div className="flex shrink-0 items-center gap-0.5">
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      onClick={() => setView("grid")}
                      aria-label="Grid view"
                      className={view === "grid" ? "bg-muted text-foreground" : "text-muted-foreground"}
                    >
                      <ViewGrid className="h-3.5 w-3.5" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon-xs"
                      onClick={() => setView("list")}
                      aria-label="List view"
                      className={view === "list" ? "bg-muted text-foreground" : "text-muted-foreground"}
                    >
                      <List className="h-3.5 w-3.5" />
                    </Button>
                  </div>
                </div>
              </div>

              <div className="flex items-center gap-5 overflow-x-auto overflow-y-hidden border-b border-border" role="tablist" aria-label="Filter projects">
                {FILTERS.map((f) => (
                  <button
                    key={f.id}
                    type="button"
                    role="tab"
                    aria-selected={filter === f.id}
                    onClick={() => setFilter(f.id)}
                    className={cn(
                      "-mb-px whitespace-nowrap border-b-2 pb-2 text-xs outline-none transition-colors focus-visible:text-foreground",
                      filter === f.id
                        ? "border-foreground text-foreground"
                        : "border-transparent text-muted-foreground hover:text-foreground",
                    )}
                  >
                    {f.label}
                    {data && f.id !== "all" && countFor(f.id) > 0 && (
                      <span className="ml-1.5 text-muted-foreground">{countFor(f.id)}</span>
                    )}
                  </button>
                ))}
              </div>

              {loading && !data ? (
                <div className={view === "grid" ? "grid gap-4 sm:grid-cols-2 lg:grid-cols-3" : "space-y-2"}>
                  {[1, 2, 3].map((i) => (
                    <Skeleton key={i} className="h-40 w-full rounded-xl" />
                  ))}
                </div>
              ) : error && !data ? (
                <div className="flex flex-wrap items-center gap-3 border-y border-destructive/30 py-3 text-sm text-destructive">
                  {error}
                  <Button variant="outline" size="sm" onClick={() => void refresh()}>
                    Retry
                  </Button>
                </div>
              ) : filtered.length === 0 ? (
                <div className="border-y border-border px-6 py-16 text-center">
                  <p className="text-sm font-medium">{projects.length === 0 ? "No projects yet" : "No matching projects"}</p>
                  <p className="mx-auto mt-1 max-w-sm text-xs text-muted-foreground">
                    {projects.length > 0
                      ? search
                        ? `No results for "${search}"`
                        : "No projects are in this state right now."
                      : isAdmin
                        ? "Create your first project to get started."
                        : "You are not a member of any project yet. Contact an admin."}
                  </p>
                  {isAdmin && projects.length === 0 && (
                    <Button size="sm" className="mt-4 gap-1.5" onClick={() => setCreateOpen(true)}>
                      <Plus className="h-4 w-4" />
                      Create project
                    </Button>
                  )}
                </div>
              ) : (
                <div
                  className={
                    view === "grid"
                      ? "grid gap-4 sm:grid-cols-2 lg:grid-cols-3"
                      : "divide-y divide-border border-y border-border"
                  }
                >
                  {filtered.map((p) => (
                    <ProjectCard key={p.id} project={p} view={view} isAdmin={isAdmin} onAddMember={setAddMemberTarget} onDelete={setDeleteTarget} />
                  ))}
                </div>
              )}
            </section>

            {data && <RecentDeployments deployments={data.recent_deployments} />}
          </div>
        </main>
      </div>
      <CreateProjectDialog open={createOpen} onOpenChange={setCreateOpen} onCreated={() => void refresh()} />
      <DeleteProjectDialog target={deleteTarget} onOpenChange={(o) => !o && setDeleteTarget(null)} onDeleted={() => void refresh()} />
      <AddMemberDialog project={addMemberTarget} open={!!addMemberTarget} onOpenChange={(o) => !o && setAddMemberTarget(null)} />
    </div>
  );
}
