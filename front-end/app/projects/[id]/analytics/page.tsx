"use client";

import { useState } from "react";
import { ProjectAnalyticsPanel } from "@/components/analytics/ProjectAnalyticsPanel";
import { ProjectRequestsPanel } from "@/components/analytics/ProjectRequestsPanel";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import { cn } from "@/lib/utils";

type Tab = "analytics" | "requests";

const TABS: { id: Tab; label: string }[] = [
  { id: "analytics", label: "Analytics" },
  { id: "requests", label: "Requests" },
];

export default function ProjectAnalyticsPage() {
  const { overview } = useLoadedProject();
  const [tab, setTab] = useState<Tab>("analytics");
  const projectId = overview.project.id;
  const isAnalytics = tab === "analytics";

  return (
    <div className="space-y-6">
      <div className="space-y-1.5">
        <h1 className="text-2xl font-semibold tracking-tight">
          {isAnalytics ? "Analytics" : "Request Logs"}
        </h1>
        <p className="max-w-3xl text-sm text-muted-foreground">
          {isAnalytics
            ? "Traffic, visitor breakdowns and edge cache behavior for this project, collected by Cloudflare."
            : "Recent requests handled at the edge, with filters for status, method, hostname and path."}
        </p>
      </div>

      <div className="flex gap-1 border-b border-border" role="tablist" aria-label="Project observability">
        {TABS.map((item) => (
          <button
            key={item.id}
            type="button"
            role="tab"
            aria-selected={tab === item.id}
            onClick={() => setTab(item.id)}
            className={cn(
              "-mb-px border-b-2 px-3 py-2 text-sm outline-none transition-colors",
              tab === item.id
                ? "border-foreground font-medium text-foreground"
                : "border-transparent text-muted-foreground hover:text-foreground",
            )}
          >
            {item.label}
          </button>
        ))}
      </div>

      <div role="tabpanel">
        {isAnalytics ? (
          <ProjectAnalyticsPanel projectId={projectId} />
        ) : (
          <ProjectRequestsPanel projectId={projectId} />
        )}
      </div>
    </div>
  );
}
