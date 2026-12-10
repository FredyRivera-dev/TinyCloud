"use client";

import { ProjectLogsPanel } from "@/components/logs/ProjectLogsPanel";
import { useLoadedProject } from "@/components/projects/ProjectProvider";

export default function ProjectLogsPage() {
  const { overview } = useLoadedProject();

  return (
    <div className="space-y-6">
      <div className="space-y-1.5">
        <h1 className="text-2xl font-semibold tracking-tight">Logs</h1>
        <p className="max-w-3xl text-sm text-muted-foreground">
          Live output from this project&apos;s containers, captured by the deployer. Pick an instance to narrow
          the stream to a single service.
        </p>
      </div>
      <ProjectLogsPanel projectId={overview.project.id} instances={overview.instances ?? []} />
    </div>
  );
}
