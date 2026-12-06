"use client";

import Link from "next/link";
import { DeploymentStatusLabel } from "@/components/status/status";
import type { DeploymentBrief } from "@/lib/api";
import { formatDuration, shortSha, timeAgo } from "@/lib/format";

export function RecentDeployments({ deployments }: { deployments: DeploymentBrief[] }) {
  return (
    <section className="space-y-3">
      <h2 className="text-lg font-semibold tracking-tight">Recent deployments</h2>
      <div className="overflow-x-auto rounded-xl border border-border bg-card">
        <table className="w-full min-w-[640px] text-left text-sm">
          <thead>
            <tr className="border-b border-border font-mono text-[11px] uppercase tracking-wider text-muted-foreground">
              <th className="px-4 py-3 font-medium">Project</th>
              <th className="px-4 py-3 font-medium">Commit</th>
              <th className="px-4 py-3 font-medium">Status</th>
              <th className="px-4 py-3 font-medium">Duration</th>
              <th className="px-4 py-3 text-right font-medium">When</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-border">
            {deployments.length === 0 ? (
              <tr>
                <td colSpan={5} className="px-4 py-8 text-center text-sm text-muted-foreground">
                  Deployments show up here as soon as a project is deployed.
                </td>
              </tr>
            ) : (
              deployments.map((d) => (
                <tr key={d.id} className="hover:bg-muted/30">
                  <td className="px-4 py-3 font-medium">
                    <Link href={`/projects/${d.project_id}`} className="hover:underline">
                      {d.project_name}
                    </Link>
                  </td>
                  <td className="max-w-[360px] px-4 py-3">
                    <Link href={`/projects/${d.project_id}/deployments/${d.id}`} className="flex items-center gap-2 hover:underline">
                      <span className="font-mono text-xs text-muted-foreground">{shortSha(d.commit_sha)}</span>
                      <span className="truncate">{d.commit_message || d.trigger}</span>
                    </Link>
                  </td>
                  <td className="px-4 py-3">
                    <DeploymentStatusLabel status={d.status} />
                  </td>
                  <td className="px-4 py-3 font-mono text-xs text-muted-foreground">
                    {formatDuration(d.started_at ?? d.created_at, d.finished_at)}
                  </td>
                  <td className="px-4 py-3 text-right text-xs text-muted-foreground">{timeAgo(d.created_at)}</td>
                </tr>
              ))
            )}
          </tbody>
        </table>
      </div>
    </section>
  );
}
