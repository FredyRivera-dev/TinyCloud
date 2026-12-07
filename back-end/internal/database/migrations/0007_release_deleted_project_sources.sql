-- Soft-deleted projects used to keep their project_sources row, which kept the
-- global (github_repo_id, branch) unique constraint occupied forever. Release
-- those links so the same repository and branch can be linked to a new project.
DELETE FROM project_sources s
USING projects p
WHERE p.id = s.project_id AND p.deleted_at IS NOT NULL;
