"use client";

import { createContext, useCallback, useContext, useEffect, useMemo, useState } from "react";
import { getProjectOverview, type ProjectOverview } from "@/lib/api";
import { useAuthStore } from "@/lib/auth-store";
import { usePolling } from "@/hooks/usePolling";

type ProjectContextValue = {
  projectId: string;
  overview: ProjectOverview | null;
  loading: boolean;
  error: string | null;
  isAdmin: boolean;
  canManage: boolean;
  refresh: () => Promise<void>;
};

const ProjectContext = createContext<ProjectContextValue | null>(null);

export function useProject(): ProjectContextValue {
  const value = useContext(ProjectContext);
  if (!value) throw new Error("useProject must be used inside ProjectProvider");
  return value;
}

/** Like useProject, but safe in shared chrome that also renders outside a project. */
export function useOptionalProject(): ProjectContextValue | null {
  return useContext(ProjectContext);
}

/** For pages rendered inside the project layout, which only mounts them once the overview is loaded. */
export function useLoadedProject(): ProjectContextValue & { overview: ProjectOverview } {
  const value = useProject();
  if (!value.overview) throw new Error("Project overview is not loaded");
  return value as ProjectContextValue & { overview: ProjectOverview };
}

export function ProjectProvider({ projectId, children }: { projectId: string; children: React.ReactNode }) {
  const token = useAuthStore((s) => s.token);
  const role = useAuthStore((s) => s.role);
  const [overview, setOverview] = useState<ProjectOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const refresh = useCallback(async () => {
    try {
      const next = await getProjectOverview(projectId);
      setOverview(next);
      setError(null);
    } catch (err) {
      const message = err instanceof Error ? err.message : "Failed to load project";
      if (message.includes("Invalid or expired token")) return;
      setError(message);
    } finally {
      setLoading(false);
    }
  }, [projectId]);

  useEffect(() => {
    if (!token) return;
    // eslint-disable-next-line react-hooks/set-state-in-effect
    setLoading(true);
    void refresh();
  }, [token, refresh]);

  const commandActive = overview?.command?.status === "queued" || overview?.command?.status === "running";
  const fast = commandActive || overview?.status === "deploying" || overview?.status === "starting";
  usePolling(refresh, fast ? 3000 : 10000, !!token);

  const isAdmin = role === "admin";
  const canManage = isAdmin || overview?.project.my_role === "owner";

  const value = useMemo(
    () => ({ projectId, overview, loading, error, isAdmin, canManage, refresh }),
    [projectId, overview, loading, error, isAdmin, canManage, refresh],
  );

  return <ProjectContext.Provider value={value}>{children}</ProjectContext.Provider>;
}
