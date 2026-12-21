import { ArrowUpCircle, ArrowUpCircleSolid } from "iconoir-react";
import { cn } from "@/lib/utils";

export function ProductionBadge({ current = false, className }: { current?: boolean; className?: string }) {
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 whitespace-nowrap rounded-full px-3 py-1 text-xs font-medium leading-none",
        current ? "bg-[#0070f3] text-white" : "border border-border text-muted-foreground",
        className,
      )}
    >
      {current ? (
        <ArrowUpCircleSolid aria-hidden className="h-4 w-4 shrink-0" />
      ) : (
        <ArrowUpCircle aria-hidden className="h-4 w-4 shrink-0" />
      )}
      Production
    </span>
  );
}
