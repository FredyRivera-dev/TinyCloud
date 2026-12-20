package api

import (
	"errors"
	"net/http"
	"strings"

	"tinycloud/backend/internal/cloudflare"
	"tinycloud/backend/internal/domains"
	"tinycloud/backend/internal/email"
)

func (s *Server) handleGetEmailSettings(w http.ResponseWriter, r *http.Request) {
	view, err := s.email.Settings(r.Context())
	if err != nil {
		s.logger.Error("load email settings failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not load email settings")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleSaveEmailSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled     bool   `json:"enabled"`
		APIKey      string `json:"api_key"`
		FromAddress string `json:"from_address"`
		FromName    string `json:"from_name"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	current := s.currentUser(r)
	if current == nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid or expired token")
		return
	}
	view, err := s.email.Configure(r.Context(), current.ID, email.ConfigureParams{
		Enabled:     req.Enabled,
		APIKey:      req.APIKey,
		FromAddress: req.FromAddress,
		FromName:    req.FromName,
	})
	if err != nil {
		if errors.Is(err, email.ErrAPIKeyRequired) || errors.Is(err, email.ErrSenderRequired) ||
			errors.Is(err, email.ErrInvalidAddress) {
			writeError(w, http.StatusBadRequest, "bad_request", err.Error())
			return
		}
		s.logger.Error("save email settings failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Could not save email settings")
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleSetupEmailDomain(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Domain string `json:"domain"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Invalid request body")
		return
	}
	req.Domain = strings.TrimSpace(req.Domain)
	if req.Domain == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "domain is required")
		return
	}
	result, err := s.email.SetupDomain(r.Context(), req.Domain)
	if err != nil {
		s.writeEmailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleVerifyEmailDomain(w http.ResponseWriter, r *http.Request) {
	view, err := s.email.VerifyDomain(r.Context())
	if err != nil {
		s.writeEmailError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleSendTestEmail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		To string `json:"to"`
	}
	_ = decodeJSON(w, r, &req)
	to := strings.TrimSpace(req.To)
	if to == "" {
		if current := s.currentUser(r); current != nil {
			to = current.Email
		}
	}
	if err := s.email.SendTest(r.Context(), to); err != nil {
		s.writeEmailError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) writeEmailError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, email.ErrAPIKeyRequired), errors.Is(err, email.ErrSenderRequired),
		errors.Is(err, email.ErrDomainRequired), errors.Is(err, email.ErrInvalidAddress):
		writeError(w, http.StatusBadRequest, "email_not_configured", err.Error())
	case errors.Is(err, domains.ErrDomainNotLinked):
		writeError(w, http.StatusBadRequest, "domain_not_linked", "Link that domain in Domains before using it for email")
	default:
		var resendErr *email.ResendError
		if errors.As(err, &resendErr) {
			writeError(w, http.StatusBadGateway, "email_failed", resendErr.Message)
			return
		}
		var cfErr *cloudflare.APIError
		if errors.As(err, &cfErr) {
			writeError(w, http.StatusBadGateway, "dns_failed", cfErr.Message)
			return
		}
		s.logger.Error("email request failed", "error", err)
		writeError(w, http.StatusInternalServerError, "internal", "Email request failed")
	}
}
