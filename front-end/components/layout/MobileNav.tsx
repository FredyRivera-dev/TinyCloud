"use client";

import { useEffect } from "react";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { useAuthStore } from "@/lib/auth-store";
import { useOptionalProject } from "@/components/projects/ProjectProvider";
import { cn } from "@/lib/utils";
import { GraphUp, Cloud, Globe, Group, Mail, ArrowLeft, ViewGrid, User, Cube, Lock, Settings, Terminal, Network, Code, Table } from "iconoir-react";
import { IoLogoGithub } from "react-icons/io";

function linkClass(active: boolean) {
  return cn(
    "flex items-center gap-2.5 rounded-md px-3 py-2 text-sm",
    active
      ? "bg-muted font-medium text-foreground"
      : "text-muted-foreground hover:bg-muted hover:text-foreground"
  );
}

export function MobileNav({ open, onNavigate }: { open: boolean; onNavigate: () => void }) {
  const pathname = usePathname();
  const role = useAuthStore((s) => s.role);
  const isAdmin = role === "admin";

  useEffect(() => {
    onNavigate();
  }, [pathname, onNavigate]);

  const segments = pathname.split("/");
  const projectId = segments[1] === "projects" && segments[2] ? segments[2] : null;
  const sub = projectId ? segments[3] ?? "" : "";
  const databaseSection = projectId && sub === "database" ? segments[4] ?? "" : "";
  const database = useOptionalProject()?.overview?.database;

  return (
    <div
      className={cn(
        "grid bg-background transition-all duration-200 lg:hidden",
        open ? "grid-rows-[1fr] border-b border-border opacity-100" : "grid-rows-[0fr] opacity-0"
      )}
    >
      <div className="overflow-hidden">
      <nav className="flex flex-col gap-0.5 px-3 py-3" aria-label="Mobile">
          {projectId ? (
            <>
              <Link href="/home" className={linkClass(false)}>
                <ArrowLeft className="h-4 w-4" />
                Projects
              </Link>
              <Link href={`/projects/${projectId}`} className={linkClass(sub === "")}>
                <ViewGrid className="h-4 w-4" />
                Overview
              </Link>
              <Link href={`/projects/${projectId}/analytics`} className={linkClass(sub === "analytics")}>
                <GraphUp className="h-4 w-4" />
                Analytics
              </Link>
              <Link href={`/projects/${projectId}/deployments`} className={linkClass(sub === "deployments")}>
                <Cube className="h-4 w-4" />
                Deployments
              </Link>
              <Link href={`/projects/${projectId}/logs`} className={linkClass(sub === "logs")}>
                <Terminal className="h-4 w-4" />
                Logs
              </Link>
              {database?.available && (
                <>
                  <div className="mt-2 px-3 pb-1 text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
                    Database
                  </div>
                  <Link
                    href={`/projects/${projectId}/database/schema`}
                    className={linkClass(databaseSection === "schema")}
                  >
                    <Network className="h-4 w-4" />
                    Schema Visualizer
                  </Link>
                  <Link
                    href={`/projects/${projectId}/database/sql`}
                    className={linkClass(databaseSection === "sql")}
                  >
                    <Code className="h-4 w-4" />
                    SQL Editor
                  </Link>
                  <Link
                    href={`/projects/${projectId}/database/tables`}
                    className={linkClass(databaseSection === "tables")}
                  >
                    <Table className="h-4 w-4" />
                    Table Editor
                  </Link>
                </>
              )}
              <Link
                href={`/projects/${projectId}/environment-variables`}
                className={linkClass(sub === "environment-variables")}
              >
                <Lock className="h-4 w-4" />
                Environment variables
              </Link>
              <Link href={`/projects/${projectId}/settings`} className={linkClass(sub === "settings")}>
                <Settings className="h-4 w-4" />
                Settings
              </Link>
            </>
          ) : (
            <>
              <Link href="/home" className={linkClass(pathname === "/home")}>
                <Cloud className="h-4 w-4" />
                Projects
              </Link>
              {isAdmin && (
                <Link href="/admin/domains" className={linkClass(pathname === "/admin/domains")}>
                  <Globe className="h-4 w-4" />
                  Domains
                </Link>
              )}
              {isAdmin && (
                <Link href="/admin/github" className={linkClass(pathname === "/admin/github")}>
                  <IoLogoGithub className="h-4 w-4" />
                  GitHub
                </Link>
              )}
              {isAdmin && (
                <Link href="/users" className={linkClass(pathname === "/users")}>
                  <Group className="h-4 w-4" />
                  Users
                </Link>
              )}
              {isAdmin && (
                <Link href="/admin/email" className={linkClass(pathname === "/admin/email")}>
                  <Mail className="h-4 w-4" />
                  Email
                </Link>
              )}
              {isAdmin && (
                <Link href="/admin/stats" className={linkClass(pathname === "/admin/stats")}>
                  <GraphUp className="h-4 w-4" />
                  Stats
                </Link>
              )}
              <Link href="/profile" className={linkClass(pathname === "/profile")}>
                <User className="h-4 w-4" />
                Profile
              </Link>
            </>
          )}
      </nav>
      </div>
    </div>
  );
}
