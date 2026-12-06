"use client";

import { useState } from "react";
import dynamic from "next/dynamic";
import { useRouter } from "next/navigation";
import { MembersCard } from "@/components/projects/MembersCard";
import { ProjectSourceCard } from "@/components/github/ProjectSourceCard";
import { useLoadedProject } from "@/components/projects/ProjectProvider";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { updateProject, validateDescription, validateProjectSlug } from "@/lib/api";
import { RefreshDouble, Trash } from "iconoir-react";

const DeleteProjectDialog = dynamic(
  () => import("@/components/projects/DeleteProjectDialog").then((m) => m.DeleteProjectDialog),
  { ssr: false },
);

function GeneralCard() {
  const { overview, isAdmin, refresh } = useLoadedProject();
  const project = overview.project;
  const [name, setName] = useState(project.name);
  const [slug, setSlug] = useState(project.slug);
  const [description, setDescription] = useState(project.description ?? "");
  const [formError, setFormError] = useState<string | null>(null);
  const [nameError, setNameError] = useState<string | null>(null);
  const [slugError, setSlugError] = useState<string | null>(null);
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);

  async function handleSave(e: React.FormEvent) {
    e.preventDefault();
    if (!name.trim()) {
      setNameError("Name is required");
      return;
    }
    setNameError(null);
    if (isAdmin) {
      const sErr = validateProjectSlug(slug.trim());
      if (sErr) {
        setSlugError(sErr);
        return;
      }
      setSlugError(null);
    }
    const dErr = validateDescription(description.trim());
    if (dErr) {
      setFormError(dErr);
      return;
    }
    setFormError(null);
    setSaved(false);
    setSaving(true);
    try {
      const updated = await updateProject(project.id, {
        name: name.trim(),
        description: description.trim(),
        ...(isAdmin ? { slug: slug.trim() } : {}),
      });
      setName(updated.name);
      setSlug(updated.slug);
      setDescription(updated.description ?? "");
      setSaved(true);
      await refresh();
    } catch (err) {
      const msg = err instanceof Error ? err.message : "Failed to update project";
      if (msg.toLowerCase().includes("slug")) setSlugError(msg);
      else if (msg.toLowerCase().includes("name")) setNameError(msg);
      else setFormError(msg);
    } finally {
      setSaving(false);
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base font-semibold tracking-tight">General</CardTitle>
        <CardDescription>
          {isAdmin
            ? "Edit the project name, slug and description."
            : "Edit the project name and description. Only admins can change the slug."}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={handleSave} className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="project-name">Name</Label>
            <Input
              id="project-name"
              value={name}
              onChange={(e) => {
                setName(e.target.value);
                setNameError(null);
                setSaved(false);
              }}
              aria-invalid={!!nameError}
              disabled={saving}
            />
            {nameError ? (
              <p className="text-xs text-destructive">{nameError}</p>
            ) : (
              <p className="text-xs text-muted-foreground">1-100 characters</p>
            )}
          </div>
          <div className="space-y-2">
            <Label htmlFor="project-slug">Slug</Label>
            <Input
              id="project-slug"
              value={slug}
              onChange={(e) => {
                setSlug(e.target.value);
                setSlugError(null);
                setSaved(false);
              }}
              aria-invalid={!!slugError}
              disabled={!isAdmin || saving}
              className="font-mono"
            />
            {slugError ? (
              <p className="text-xs text-destructive">{slugError}</p>
            ) : (
              <p className="text-xs text-muted-foreground">
                {isAdmin ? "3-40 chars: lowercase letters, numbers and hyphens" : "Only admins can change the slug"}
              </p>
            )}
          </div>
          <div className="space-y-2">
            <Label htmlFor="project-description">Description</Label>
            <Textarea
              id="project-description"
              value={description}
              onChange={(e) => {
                setDescription(e.target.value);
                setSaved(false);
              }}
              maxLength={1000}
              rows={3}
              disabled={saving}
            />
            <p className="text-xs text-muted-foreground">{description.trim().length}/1000</p>
          </div>
          {formError && (
            <div className="rounded-md border border-destructive/30 bg-destructive/10 px-3 py-2 text-sm text-destructive">{formError}</div>
          )}
          <div className="flex items-center gap-3">
            <Button type="submit" disabled={saving} className="gap-1.5">
              {saving ? (
                <>
                  <RefreshDouble className="h-4 w-4 animate-spin" />
                  Saving...
                </>
              ) : (
                "Save changes"
              )}
            </Button>
            {saved && <span className="text-xs text-emerald-500">Project updated</span>}
          </div>
        </form>
      </CardContent>
    </Card>
  );
}

export default function ProjectSettingsPage() {
  const router = useRouter();
  const { overview, canManage, isAdmin, refresh } = useLoadedProject();
  const project = overview.project;
  const [deleteOpen, setDeleteOpen] = useState(false);

  return (
    <div className="space-y-6">
      <div className="space-y-1">
        <h1 className="text-2xl font-semibold tracking-tight">Settings</h1>
        <p className="text-sm text-muted-foreground">Project details, repository, members and danger zone.</p>
      </div>

      {canManage && <GeneralCard key={project.updated_at} />}

      <ProjectSourceCard
        projectId={project.id}
        source={overview.source}
        loading={false}
        canManage={canManage}
        onChanged={refresh}
      />

      <MembersCard project={project} canManage={canManage} />

      {isAdmin && (
        <section className="space-y-3">
          <div>
            <h2 className="text-base font-semibold tracking-tight">Danger zone</h2>
            <p className="text-xs text-muted-foreground">Irreversible actions for this project.</p>
          </div>
          <div className="flex flex-col gap-3 rounded-xl border border-destructive/30 bg-destructive/5 p-4 sm:flex-row sm:items-center sm:justify-between">
            <div className="space-y-0.5">
              <p className="text-sm font-medium">Delete this project</p>
              <p className="text-xs text-muted-foreground">
                Stops and removes its containers, volumes, domains and variables. This cannot be undone.
              </p>
            </div>
            <Button variant="destructive" size="sm" className="shrink-0 gap-1.5" onClick={() => setDeleteOpen(true)}>
              <Trash className="h-4 w-4" />
              Delete project
            </Button>
          </div>
        </section>
      )}

      <DeleteProjectDialog
        target={deleteOpen ? project : null}
        onOpenChange={(open) => !open && setDeleteOpen(false)}
        onDeleted={() => router.replace("/home")}
      />
    </div>
  );
}
