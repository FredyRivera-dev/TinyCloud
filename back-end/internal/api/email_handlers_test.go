package api

import (
	"net/http"
	"testing"
)

func TestEmailSettingsAdminAPI(t *testing.T) {
	f := newFlow(t)
	t.Cleanup(func() {
		_, _ = f.pool.Exec(f.ctx, `
			UPDATE email_settings SET enabled = false, resend_api_key_enc = NULL,
			from_address = '', from_name = '', domain_id = NULL, resend_domain_id = '',
			resend_domain_name = '', domain_status = '', records_json = '[]'::jsonb,
			last_error = '', notify_since = now() WHERE id = 1`)
	})

	status, body := f.call("GET", "/admin/email", nil)
	expect(t, status, http.StatusOK, "get email settings", body)
	if body["enabled"] != false || body["api_key_set"] != false {
		t.Fatalf("unexpected empty settings: %v", body)
	}

	status, body = f.call("PUT", "/admin/email", map[string]any{
		"enabled": false, "from_address": "alerts@example.com", "from_name": "TinyCloud",
	})
	expect(t, status, http.StatusOK, "save email settings", body)
	if body["from_address"] != "alerts@example.com" || body["from_name"] != "TinyCloud" {
		t.Fatalf("save response: %v", body)
	}

	status, body = f.call("PUT", "/admin/email", map[string]any{
		"enabled": true, "from_address": "alerts@example.com",
	})
	expect(t, status, http.StatusBadRequest, "enable without an API key", body)

	status, body = f.call("PUT", "/admin/email", map[string]any{
		"enabled": false, "from_address": "not-an-address",
	})
	expect(t, status, http.StatusBadRequest, "invalid sender", body)

	status, body = f.call("PUT", "/admin/email", map[string]any{
		"enabled": false, "api_key": "re_test", "from_address": "alerts@example.com",
	})
	expect(t, status, http.StatusOK, "store API key", body)
	if body["api_key_set"] != true {
		t.Fatalf("API key was not stored: %v", body)
	}

	status, body = f.call("POST", "/admin/email/domain", map[string]any{"domain": "mail.example.com"})
	expect(t, status, http.StatusBadRequest, "domain not linked", body)
	if body["error"] != "domain_not_linked" {
		t.Fatalf("unexpected error: %v", body)
	}

	status, body = f.call("POST", "/admin/email/domain/verify", nil)
	expect(t, status, http.StatusBadRequest, "verify without a domain", body)
	if body["error"] != "email_not_configured" {
		t.Fatalf("unexpected error: %v", body)
	}
}
