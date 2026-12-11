"use client";

import {
  DatabaseError,
  DatabaseLoading,
  DatabaseShell,
  useDatabase,
} from "@/components/database/DatabaseShell";
import { SchemaVisualizer } from "@/components/database/SchemaVisualizer";
import { useDatabaseSchema } from "@/hooks/useDatabaseSchema";

export default function ProjectSchemaPage() {
  return (
    <DatabaseShell>
      <SchemaPanel />
    </DatabaseShell>
  );
}

function SchemaPanel() {
  const { projectId, service } = useDatabase();
  const { schema, error, loading, reload } = useDatabaseSchema(projectId, service);

  if (error) return <DatabaseError message={error} onRetry={reload} />;
  if (loading || !schema) return <DatabaseLoading label="Reading schemas and relationships..." />;
  return <SchemaVisualizer schema={schema} projectId={projectId} />;
}
