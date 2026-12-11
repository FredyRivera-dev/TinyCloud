"use client";

import { DatabaseShell } from "@/components/database/DatabaseShell";
import { SqlEditor } from "@/components/database/SqlEditor";

export default function ProjectSqlPage() {
  return (
    <DatabaseShell>
      <SqlEditor />
    </DatabaseShell>
  );
}
