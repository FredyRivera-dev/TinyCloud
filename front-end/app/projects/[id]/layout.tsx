"use client";

import { useEffect } from "react";
import { useParams, useRouter } from "next/navigation";
import { useAuthStore } from "@/lib/auth-store";
import { ProjectProvider, useProject } from "@/components/projects/ProjectProvider";
import { ProjectSidebar } from "@/components/layout/ProjectSidebar";
import { AppHeader } from "@/components/layout/AppHeader";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";

function Shell({ children }: { children: React.ReactNode }) {
  const router = useRouter();
  const { projectId, overview, loading, error } = useProject();
  const project = overview?.project;

  let body: React.ReactNode = children;
  if (!project && loading) {
    body = (
      <div className="space-y-4">
        <Skeleton className="h-8 w-56" />
        <Skeleton className="h-40 w-full" />
        <Skeleton className="h-48 w-full" />
      </div>
    );
  } else if (!project) {
    body = (
      <Card className="border-destructive/30 bg-destructive/5">
        <CardContent className="py-8 text-center">
          <p className="text-sm text-destructive">{error ?? "Project not found"}</p>
          <Button variant="outline" size="sm" className="mt-3" onClick={() => router.push("/home")}>
            Go home
          </Button>
        </CardContent>
      </Card>
    );
  }

  return (
    <div className="flex min-h-screen bg-background text-foreground">
      <ProjectSidebar projectId={projectId} projectName={project?.name ?? "..."} />
      <div className="flex min-h-screen min-w-0 flex-1 flex-col">
        <AppHeader title={project?.name ?? "Project"} description={project?.slug} />
        <main className="flex-1 bg-background">
          <div className="mx-auto w-full max-w-6xl px-4 py-6 lg:px-6">{body}</div>
        </main>
      </div>
    </div>
  );
}

export default function ProjectLayout({ children }: { children: React.ReactNode }) {
  const params = useParams<{ id: string }>();
  const router = useRouter();
  const token = useAuthStore((s) => s.token);

  useEffect(() => {
    if (token === null) {
      const timer = setTimeout(() => {
        if (!useAuthStore.getState().token) router.replace("/login");
      }, 100);
      return () => clearTimeout(timer);
    }
    if (!token) router.replace("/login");
  }, [token, router]);

  return (
    <ProjectProvider projectId={params.id}>
      <Shell>{children}</Shell>
    </ProjectProvider>
  );
}
