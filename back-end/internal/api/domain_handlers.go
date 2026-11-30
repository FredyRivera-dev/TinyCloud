package api

import (
	"errors"
	"net/http"

	"tinycloud/backend/internal/cloudflare"
	"tinycloud/backend/internal/domains"
	"tinycloud/backend/internal/secrets"
)

func (s *Server) handleListDomains(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.domains.List(r.Context())
	if err != nil {
		s.logger.Error("list domains failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	writeJSON(w, http.StatusOK, accounts)
}

func (s *Server) handleLinkDomain(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain    string `json:"domain"`
		Subdomain string `json:"subdomain"`
		APIToken  string `json:"api_token"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}

	result, err := s.domains.Link(r.Context(), domains.LinkParams{
		Domain:    req.Domain,
		Subdomain: req.Subdomain,
		APIToken:  req.APIToken,
	})
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) handleSyncDomain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	result, err := s.domains.Sync(r.Context(), id)
	if err != nil {
		s.writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleUnlinkDomain(w http.ResponseWriter, r *http.Request) {
	id, ok := pathUUID(w, r, "id")
	if !ok {
		return
	}
	canonical, err := s.github.IsCanonicalDomain(r.Context(), id)
	if err != nil {
		s.logger.Error("check canonical domain failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Internal server error")
		return
	}
	if canonical {
		writeError(w, http.StatusConflict, "domain_in_use", "This domain is used by the GitHub App. Remove the GitHub App configuration before unlinking it.")
		return
	}
	if err := s.domains.Unlink(r.Context(), id); err != nil {
		s.writeDomainError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDomainUsage(w http.ResponseWriter, r *http.Request) {
	days, err := parseQueryInt(r, "days", 7, 1, 30)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	usage, err := s.domains.Usage(r.Context(), days)
	if err != nil {
		s.logger.Error("domain usage failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load domain usage")
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

func (s *Server) writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domains.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Domain not found")
	case errors.Is(err, domains.ErrAccountNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Cloudflare account not found")
	case errors.Is(err, domains.ErrInvalidDomain),
		errors.Is(err, domains.ErrInvalidSubdomain),
		errors.Is(err, domains.ErrTokenRequired),
		errors.Is(err, cloudflare.ErrZoneNotFound):
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
	case errors.Is(err, domains.ErrZoneInactive):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, domains.ErrDomainTaken),
		errors.Is(err, domains.ErrHostnameTaken),
		errors.Is(err, domains.ErrDNSConflict),
		errors.Is(err, cloudflare.ErrConflict):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, cloudflare.ErrUnauthorized):
		writeError(w, http.StatusForbidden, "forbidden",
			"Cloudflare rejected the API token. It needs Zone Read, DNS Edit, Cloudflare Tunnel Edit and Analytics Read permissions for this domain.")
	case errors.Is(err, secrets.ErrInvalidCiphertext):
		writeError(w, http.StatusConflict, "encryption_key_mismatch",
			"The stored Cloudflare API token could not be decrypted. Restore ENCRYPTION_KEY or re-link the domain with a new API token.")
	case errors.Is(err, cloudflare.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Cloudflare resource not found")
	default:
		s.logger.Error("domain operation failed", "error", err)
		writeError(w, http.StatusBadGateway, "cloudflare_error",
			"Cloudflare request failed. Check the API token permissions and try again.")
	}
}
