"use client";

import Image from "next/image";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { ArrowLeft, Cube, GraphUp, Lock, Settings, Terminal, ViewGrid } from "iconoir-react";
import { cn } from "@/lib/utils";

type Props = {
  projectId: string;
  projectName: string;
};

const ITEMS = [
  { href: "", label: "Overview", icon: ViewGrid },
  { href: "/analytics", label: "Analytics", icon: GraphUp },
  { href: "/deployments", label: "Deployments", icon: Cube },
  { href: "/logs", label: "Logs", icon: Terminal },
  { href: "/environment-variables", label: "Environment variables", icon: Lock },
  { href: "/settings", label: "Settings", icon: Settings },
] as const;

export function ProjectSidebar({ projectId, projectName }: Props) {
  const pathname = usePathname();
  const base = `/projects/${projectId}`;

  function isActive(href: string) {
    if (href === "") return pathname === base;
    return pathname === `${base}${href}` || pathname.startsWith(`${base}${href}/`);
  }

  return (
    <aside className="group/sidebar hidden shrink-0 flex-col rounded-xl bg-sidebar lg:flex w-[56px] hover:w-[240px] transition-all duration-200 overflow-hidden sticky top-3 h-[calc(100vh-1.5rem)] self-start m-3 mr-0">
      <nav className="flex flex-1 flex-col gap-1 p-2 pt-3">
        <div className="mb-2 flex items-center justify-center gap-0 py-1 group-hover/sidebar:justify-start group-hover/sidebar:gap-3 group-hover/sidebar:px-2.5">
          <Image src="/logo.svg" alt="TinyCloud" width={32} height={32} className="h-8 w-8 shrink-0" />
          <span className="hidden whitespace-nowrap text-sm font-semibold tracking-tight group-hover/sidebar:block">TinyCloud</span>
        </div>

        <Link
          href="/home"
          className="mb-1 flex items-center gap-3 rounded-md px-2.5 py-2 text-sm text-muted-foreground hover:bg-muted hover:text-foreground"
        >
          <ArrowLeft className="h-[18px] w-[18px] shrink-0" />
          <span className="whitespace-nowrap opacity-0 group-hover/sidebar:opacity-100 transition-opacity duration-150 overflow-hidden">
            Back to projects
          </span>
        </Link>

        <div className="my-1 h-px bg-border opacity-0 group-hover/sidebar:opacity-100 transition-opacity" />

        <div className="mb-1 truncate px-2 text-xs font-medium text-muted-foreground opacity-0 group-hover/sidebar:opacity-100 transition-opacity whitespace-nowrap overflow-hidden">
          {projectName}
        </div>

        {ITEMS.map(({ href, label, icon: Icon }) => (
          <Link
            key={label}
            href={`${base}${href}`}
            aria-current={isActive(href) ? "page" : undefined}
            className={cn(
              "flex items-center gap-3 rounded-md px-2.5 py-2 text-sm",
              isActive(href)
                ? "bg-muted font-medium text-foreground"
                : "text-muted-foreground hover:bg-muted hover:text-foreground",
            )}
          >
            <Icon className="h-[18px] w-[18px] shrink-0" />
            <span className="whitespace-nowrap opacity-0 group-hover/sidebar:opacity-100 transition-opacity duration-150 overflow-hidden">
              {label}
            </span>
          </Link>
        ))}
      </nav>
    </aside>
  );
}
