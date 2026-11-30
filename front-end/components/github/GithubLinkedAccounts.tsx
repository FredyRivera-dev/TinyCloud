"use client";

import { IoLogoGithub } from "react-icons/io";
import { cn } from "@/lib/utils";
import type { GitHubLinkedAccount } from "@/lib/api";

type Props = {
  accounts?: GitHubLinkedAccount[];
  className?: string;
};

export function GithubLinkedAccounts({ accounts, className }: Props) {
  if (!accounts || accounts.length === 0) return null;
  return (
    <div className={cn("flex flex-wrap items-center gap-2", className)}>
      {accounts.map((account) => (
        <a
          key={account.login}
          href={`https://github.com/${account.login}`}
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex items-center gap-1.5 rounded-md border border-border bg-muted/20 px-2 py-1 text-xs text-muted-foreground transition-colors hover:text-foreground"
        >
          <IoLogoGithub className="h-3.5 w-3.5 shrink-0" />
          <span className="font-mono">{account.login}</span>
        </a>
      ))}
    </div>
  );
}
