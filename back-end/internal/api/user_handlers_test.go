package api

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
)

func uniqueEmail(prefix string) string {
	return prefix + "-" + uuid.NewString()[:8] + "@example.com"
}

func uniqueUsername(prefix string) string {
	return prefix + "-" + uuid.NewString()[:8]
}

func TestOnlyAdminsCanChangeTheirOwnEmail(t *testing.T) {
	f := newFlow(t)

	status, body := f.call("PATCH", "/auth/me", map[string]any{"email": uniqueEmail("self-admin")})
	expect(t, status, http.StatusOK, "admin changes own email", body)

	email := uniqueEmail("self-member")
	username := uniqueUsername("self-member")
	status, body = f.call("POST", "/admin/users", map[string]any{
		"email": email, "username": username, "display_name": "Self Member",
		"password": "password123", "role": "user",
	})
	expect(t, status, http.StatusCreated, "create member", body)
	memberID, _ := body["id"].(string)
	t.Cleanup(func() {
		_, _ = f.pool.Exec(f.ctx, `DELETE FROM users WHERE id = $1`, memberID)
	})

	status, body = f.call("POST", "/auth/login", map[string]any{"identifier": username, "password": "password123"})
	expect(t, status, http.StatusOK, "member login", body)
	memberToken, _ := body["token"].(string)
	if memberToken == "" {
		t.Fatalf("login did not return a token: %v", body)
	}

	adminToken := f.token
	f.token = memberToken
	status, body = f.call("PATCH", "/auth/me", map[string]any{"email": uniqueEmail("not-allowed")})
	f.token = adminToken
	expect(t, status, http.StatusForbidden, "member changes own email", body)
}

func TestAdminCanDisableAndEnableUsers(t *testing.T) {
	f := newFlow(t)
	email := uniqueEmail("suspend")
	username := uniqueUsername("suspend")
	status, body := f.call("POST", "/admin/users", map[string]any{
		"email": email, "username": username, "display_name": "Suspend Me",
		"password": "password123", "role": "user",
	})
	expect(t, status, http.StatusCreated, "create member", body)
	id, _ := body["id"].(string)
	t.Cleanup(func() {
		_, _ = f.pool.Exec(f.ctx, `DELETE FROM users WHERE id = $1`, id)
	})

	status, body = f.call("POST", "/auth/login", map[string]any{"identifier": username, "password": "password123"})
	expect(t, status, http.StatusOK, "member login", body)
	memberToken, _ := body["token"].(string)
	adminToken := f.token

	f.token = memberToken
	status, _ = f.call("GET", "/auth/me", nil)
	expect(t, status, http.StatusOK, "member session", nil)

	f.token = adminToken
	status, body = f.call("PATCH", "/admin/users/"+id, map[string]any{"disabled": true})
	expect(t, status, http.StatusOK, "disable member", body)
	if body["disabled_at"] == nil {
		t.Fatalf("disabled_at was not set: %v", body)
	}

	f.token = memberToken
	status, _ = f.call("GET", "/auth/me", nil)
	expect(t, status, http.StatusUnauthorized, "disabled session is cut", nil)

	status, body = f.call("POST", "/auth/login", map[string]any{"identifier": username, "password": "password123"})
	expect(t, status, http.StatusForbidden, "disabled login", body)
	if body["error"] != "account_disabled" {
		t.Fatalf("unexpected login error: %v", body)
	}

	f.token = adminToken
	status, body = f.call("PATCH", "/admin/users/"+id, map[string]any{"disabled": false})
	expect(t, status, http.StatusOK, "enable member", body)
	if body["disabled_at"] != nil {
		t.Fatalf("disabled_at was not cleared: %v", body)
	}

	f.token = memberToken
	status, _ = f.call("GET", "/auth/me", nil)
	expect(t, status, http.StatusOK, "reenabled session", nil)

	f.token = adminToken
	status, body = f.call("PATCH", "/admin/users/"+f.userID, map[string]any{"disabled": true})
	expect(t, status, http.StatusBadRequest, "self disable is rejected", body)
}

func TestAdminCanEditOnlyNonAdminEmails(t *testing.T) {
	f := newFlow(t)
	created := make([]string, 0)
	t.Cleanup(func() {
		for _, id := range created {
			_, _ = f.pool.Exec(f.ctx, `DELETE FROM users WHERE id = $1`, id)
		}
	})

	status, body := f.call("POST", "/admin/users", map[string]any{
		"email": uniqueEmail("member"), "username": uniqueUsername("member"),
		"display_name": "Member", "password": "password123", "role": "user",
	})
	expect(t, status, http.StatusCreated, "create member", body)
	memberID, _ := body["id"].(string)
	created = append(created, memberID)

	newEmail := uniqueEmail("member-updated")
	status, body = f.call("PATCH", "/admin/users/"+memberID, map[string]any{"email": newEmail})
	expect(t, status, http.StatusOK, "update member email", body)
	if body["email"] != newEmail {
		t.Fatalf("email = %v, want %s", body["email"], newEmail)
	}

	status, body = f.call("PATCH", "/admin/users/"+memberID, map[string]any{"email": "not-an-email"})
	expect(t, status, http.StatusBadRequest, "invalid email", body)

	var adminEmail string
	if err := f.pool.QueryRow(f.ctx, `SELECT email FROM users WHERE id = $1`, f.userID).Scan(&adminEmail); err != nil {
		t.Fatalf("load admin email: %v", err)
	}
	status, body = f.call("PATCH", "/admin/users/"+memberID, map[string]any{"email": adminEmail})
	expect(t, status, http.StatusConflict, "duplicate email", body)

	status, body = f.call("POST", "/admin/users", map[string]any{
		"email": uniqueEmail("admin-target"), "username": uniqueUsername("admin-target"),
		"display_name": "Admin Target", "password": "password123", "role": "admin",
	})
	expect(t, status, http.StatusCreated, "create admin", body)
	adminID, _ := body["id"].(string)
	created = append(created, adminID)

	status, body = f.call("PATCH", "/admin/users/"+adminID, map[string]any{"email": uniqueEmail("admin-updated")})
	expect(t, status, http.StatusForbidden, "admin target is protected", body)
}
