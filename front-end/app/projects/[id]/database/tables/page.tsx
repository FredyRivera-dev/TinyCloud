"use client";

import {
  DatabaseError,
  DatabaseLoading,
  DatabaseShell,
  useDatabase,
} from "@/components/database/DatabaseShell";
import { TableExplorer } from "@/components/database/TableExplorer";
import { useDatabaseSchema } from "@/hooks/useDatabaseSchema";

export default function ProjectTablesPage() {
  return (
    <DatabaseShell>
      <TablesPanel />
    </DatabaseShell>
  );
}

function TablesPanel() {
  const { projectId, service } = useDatabase();
  const { schema, error, loading, reload } = useDatabaseSchema(projectId, service);

  if (error) return <DatabaseError message={error} onRetry={reload} />;
  if (loading || !schema) return <DatabaseLoading label="Reading tables and columns..." />;
  return <TableExplorer schema={schema} projectId={projectId} />;
}
