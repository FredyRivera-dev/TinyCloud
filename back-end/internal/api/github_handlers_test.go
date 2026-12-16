package api

import (
	"testing"

	"tinycloud/backend/internal/github"
	"tinycloud/backend/internal/projects"
)

func TestValidSourceRepo(t *testing.T) {
	for _, valid := range []string{"owner/name", "acme.io/demo.js", "org/my_repo-2"} {
		if !validSourceRepo(valid) {
			t.Fatalf("expected %q to be valid", valid)
		}
	}
	for _, invalid := range []string{"", "owner", "owner/", "/name", "owner/name/extra", "owner/na me", "owner/na:me"} {
		if validSourceRepo(invalid) {
			t.Fatalf("expected %q to be invalid", invalid)
		}
	}
}

func TestCanManageProjectSource(t *testing.T) {
	owner := "owner"
	member := "member"
	ownerProject := projects.Project{MyRole: &owner}
	memberProject := projects.Project{MyRole: &member}
	if !canManageProjectSource(memberProject, "admin") {
		t.Fatal("instance admins can manage sources")
	}
	if !canManageProjectSource(ownerProject, "member") {
		t.Fatal("project owners can manage sources")
	}
	if canManageProjectSource(memberProject, "member") {
		t.Fatal("regular project members cannot configure sources")
	}
}

func TestIsGeneratedConfigCommit(t *testing.T) {
	if !isGeneratedConfigCommit(&pushHeadCommit{
		Message: github.CommitConfigMessage,
		Added:   []string{"tinycloud.json"},
	}) {
		t.Fatal("generated config commit must be recognized")
	}
	if isGeneratedConfigCommit(nil) {
		t.Fatal("nil head commit must not match")
	}
	if isGeneratedConfigCommit(&pushHeadCommit{
		Message: github.CommitConfigMessage,
		Added:   []string{"tinycloud.json", "README.md"},
	}) {
		t.Fatal("commit with additional files must still deploy")
	}
	if isGeneratedConfigCommit(&pushHeadCommit{
		Message: "Update tinycloud.json",
		Added:   []string{"tinycloud.json"},
	}) {
		t.Fatal("unrelated commit message must not be skipped")
	}
	if isGeneratedConfigCommit(&pushHeadCommit{
		Message:  github.CommitConfigMessage,
		Added:    []string{"tinycloud.json"},
		Modified: []string{"compose.yaml"},
	}) {
		t.Fatal("commit that also modifies other files must still deploy")
	}
}
