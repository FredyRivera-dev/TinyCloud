"use client";

import Link from "next/link";
import { DeploymentStatusLabel } from "@/components/status/status";
import type { DeploymentBrief } from "@/lib/api";
import { formatDuration, shortSha, timeAgo } from "@/lib/format";

export function RecentDeployments({ deployments }: { deployments: DeploymentBrief[] }) {
  return (
    <section className="space-y-3">
      <div className="flex items-baseline justify-between gap-3">
        <h2 className="text-sm font-medium">Recent deployments</h2>
        <span className="text-xs text-muted-foreground">Across all projects</span>
      </div>
      <div className="overflow-x-auto border-y border-border">
        <table className="w-full min-w-[680px] text-left text-sm">
          <thead>
            <tr className="border-b border-border text-xs text-muted-foreground">
              <th className="py-2.5 pr-4 font-medium">Project</th>
              <th className="py-2.5 pr-4 font-medium">Commit</th>
              <th className="py-2.5 pr-4 font-medium">Status</th>
              <th className="py-2.5 pr-4 font-medium">Duration</th>
              <th className="py-2.5 text-right font-medium">Deployed</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {deployments.length === 0 ? (
              <tr>
                <td colSpan={5} className="py-10 text-center text-sm text-muted-foreground">
                  No deployments yet. The first deploy will show up here.
                </td>
              </tr>
            ) : (
              deployments.map((d) => (
                <tr key={d.id} className="transition-colors hover:bg-muted/20">
                  <td className="py-3 pr-4">
                    <Link href={`/projects/${d.project_id}`} className="text-sm font-medium hover:underline">
                      {d.project_name}
                    </Link>
                    <p className="mt-0.5 font-mono text-[11px] text-muted-foreground">{d.branch}</p>
                  </td>
                  <td className="max-w-[380px] py-3 pr-4">
                    <Link href={`/projects/${d.project_id}/deployments/${d.id}`} className="group/commit block">
                      <p className="truncate text-xs text-foreground group-hover/commit:underline">
                        {d.commit_message || d.trigger}
                      </p>
                      <p className="mt-0.5 font-mono text-[11px] text-muted-foreground">{shortSha(d.commit_sha)}</p>
                    </Link>
                  </td>
                  <td className="py-3 pr-4">
                    <DeploymentStatusLabel status={d.status} />
                  </td>
                  <td className="py-3 pr-4 font-mono text-[11px] text-muted-foreground">
                    {formatDuration(d.started_at ?? d.created_at, d.finished_at)}
                  </td>
                  <td className="py-3 text-right text-xs text-muted-foreground">{timeAgo(d.created_at)}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}
