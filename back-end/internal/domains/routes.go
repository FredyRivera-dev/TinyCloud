package domains

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	projectRouteHostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	projectRouteService  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
	projectRouteSlug     = regexp.MustCompile(`^[a-z0-9-]{3,40}$`)
)

var (
	ErrDomainNotLinked = errors.New("domain is not linked to a Cloudflare account")
	ErrRouteConflict   = errors.New("route is managed by another project")
	ErrInvalidRoute    = errors.New("invalid project route")
)

type ProjectRoute struct {
	Hostname string
	Service  string
	Port     int
}

type AppliedRoute struct {
	ID          string `json:"id"`
	DomainID    string `json:"domain_id"`
	AccountID   string `json:"account_id"`
	Hostname    string `json:"hostname"`
	Service     string `json:"service"`
	Target      string `json:"target"`
	DNSRecordID string `json:"dns_record_id,omitempty"`
}

type ConnectorRoute struct {
	Hostname string `json:"hostname"`
	Target   string `json:"target"`
}

type ConnectorBundle struct {
	AccountID   string           `json:"account_id"`
	CFAccountID string           `json:"cf_account_id"`
	AccountName string           `json:"account_name"`
	TunnelID    string           `json:"tunnel_id"`
	TunnelName  string           `json:"tunnel_name"`
	Token       string           `json:"token"`
	Networks    []string         `json:"networks"`
	Routes      []ConnectorRoute `json:"routes"`
}

// ApplyProjectRoutes creates or updates the public routes declared by a
// deployment, then reconciles each affected account. New routes are written
// and published before routes that disappeared are removed.
func (s *Service) ApplyProjectRoutes(ctx context.Context, projectID, deploymentID, projectSlug string, routes []ProjectRoute) ([]AppliedRoute, error) {
	if !projectRouteSlug.MatchString(projectSlug) {
		return nil, fmt.Errorf("%w: invalid project slug", ErrInvalidRoute)
	}

	accounts, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	desired := make(map[string]string, len(routes))
	for _, route := range routes {
		if len(route.Hostname) > 253 || !projectRouteHostname.MatchString(route.Hostname) {
			return nil, fmt.Errorf("%w: invalid hostname %q", ErrInvalidRoute, route.Hostname)
		}
		if !projectRouteService.MatchString(route.Service) {
			return nil, fmt.Errorf("%w: invalid service %q", ErrInvalidRoute, route.Service)
		}
		if route.Port < 1 || route.Port > 65535 {
			return nil, fmt.Errorf("%w: invalid port for %s", ErrInvalidRoute, route.Hostname)
		}
		alias := "tc-" + projectSlug + "-" + route.Service
		if len(alias) > 63 {
			return nil, fmt.Errorf("%w: service alias %q exceeds the Docker DNS label limit", ErrInvalidRoute, alias)
		}
		desired[route.Hostname] = fmt.Sprintf("http://%s:%d", alias, route.Port)
	}

	affected := map[string]bool{}
	applied := make([]AppliedRoute, 0, len(routes))
	for _, route := range routes {
		account, domain, ok := findDomainForHostname(accounts, route.Hostname)
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrDomainNotLinked, route.Hostname)
		}
		target := desired[route.Hostname]
		existing, err := s.store.RouteByHostname(ctx, route.Hostname)
		switch {
		case err == nil:
			if existing.Kind == "main" {
				return nil, fmt.Errorf("%w: %s is the platform route", ErrRouteConflict, route.Hostname)
			}
			if existing.ProjectID != projectID {
				return nil, fmt.Errorf("%w: %s is owned by another project", ErrRouteConflict, route.Hostname)
			}
			if err := s.store.UpdateServiceRoute(ctx, existing.ID, projectID, deploymentID, route.Service, target); err != nil {
				return nil, err
			}
			existing.ProjectID = projectID
			existing.DeploymentID = deploymentID
			existing.Service = route.Service
			existing.Target = target
			existing.State = "pending"
			applied = append(applied, appliedRoute(account.ID, existing))
		case errors.Is(err, ErrNotFound):
			created, err := s.store.CreateServiceRoute(ctx, domain.ID, projectID, deploymentID, route.Hostname, route.Service, target)
			if err != nil {
				return nil, err
			}
			applied = append(applied, appliedRoute(account.ID, created))
		default:
			return nil, err
		}
		affected[account.ID] = true
	}

	for accountID := range affected {
		if err := s.syncAccountByID(ctx, accountID); err != nil {
			return nil, err
		}
	}

	for i := range applied {
		if err := s.store.SetRouteState(ctx, applied[i].ID, "active"); err != nil {
			return nil, err
		}
		if current, err := s.store.RouteByHostname(ctx, applied[i].Hostname); err == nil {
			applied[i].DNSRecordID = current.DNSRecordID
		}
	}

	// Remove routes that this project no longer declares. They are marked
	// removing first so the next ingress sync excludes them before their DNS
	// records and rows are deleted.
	stale, err := s.store.ProjectRoutes(ctx, projectID)
	if err != nil {
		return nil, err
	}
	removeAccounts := map[string]bool{}
	staleByID := map[string]Route{}
	for _, route := range stale {
		if _, keep := desired[route.Hostname]; keep {
			continue
		}
		if err := s.store.SetRouteState(ctx, route.ID, "removing"); err != nil {
			return nil, err
		}
		staleByID[route.ID] = route
		if domain, err := s.store.DomainByID(ctx, route.DomainID); err == nil {
			removeAccounts[domain.AccountID] = true
		}
	}
	for accountID := range removeAccounts {
		if err := s.syncAccountByID(ctx, accountID); err != nil {
			return nil, err
		}
	}
	for _, route := range staleByID {
		if err := s.removeRoute(ctx, route); err != nil {
			return nil, err
		}
	}

	s.invalidateUsage()
	return applied, nil
}

// syncAccountByID serializes Cloudflare work for one account without holding
// a global lock.
func (s *Service) syncAccountByID(ctx context.Context, accountID string) error {
	unlock := s.accountLocks.Lock(accountID)
	defer unlock()
	account, err := s.store.AccountByID(ctx, accountID)
	if err != nil {
		return err
	}
	token, err := s.decrypt(account.APITokenEnc)
	if err != nil {
		return err
	}
	_, err = s.syncAccount(ctx, account, token)
	return err
}

// removeRoute deletes the DNS record of a stale route before its row. If
// Cloudflare fails, the row stays in state removing so a later reconcile can
// retry; deleting the row first would orphan the DNS record forever.
func (s *Service) removeRoute(ctx context.Context, route Route) error {
	domain, err := s.store.DomainByID(ctx, route.DomainID)
	if err != nil {
		return err
	}
	unlock := s.accountLocks.Lock(domain.AccountID)
	defer unlock()
	account, err := s.store.AccountByID(ctx, domain.AccountID)
	if err != nil {
		return err
	}
	token, err := s.decrypt(account.APITokenEnc)
	if err != nil {
		return err
	}
	recordID := route.DNSRecordID
	if recordID == "" {
		record, err := s.cf.FindDNSRecord(ctx, token, domain.ZoneID, route.Hostname)
		if err != nil {
			return err
		}
		if record != nil {
			recordID = record.ID
		}
	}
	if recordID != "" {
		if err := s.cf.DeleteDNSRecord(ctx, token, domain.ZoneID, recordID); err != nil {
			return err
		}
	}
	return s.store.DeleteRoute(ctx, route.ID)
}

func appliedRoute(accountID string, route Route) AppliedRoute {
	return AppliedRoute{
		ID:          route.ID,
		DomainID:    route.DomainID,
		AccountID:   accountID,
		Hostname:    route.Hostname,
		Service:     route.Service,
		Target:      route.Target,
		DNSRecordID: route.DNSRecordID,
	}
}

func findDomainForHostname(accounts []Account, hostname string) (Account, Domain, bool) {
	hostname = strings.ToLower(hostname)
	var bestAccount Account
	var bestDomain Domain
	found := false
	for _, account := range accounts {
		for _, domain := range account.Domains {
			name := strings.ToLower(domain.Name)
			if hostname != name && !strings.HasSuffix(hostname, "."+name) {
				continue
			}
			if !found || len(name) > len(bestDomain.Name) {
				bestAccount = account
				bestDomain = domain
				found = true
			}
		}
	}
	return bestAccount, bestDomain, found
}

// ConnectorBundles returns the account-level connector desired state. The API
// owns Cloudflare credentials; the deployer only receives a short-lived tunnel
// token over the private control channel.
func (s *Service) ConnectorBundles(ctx context.Context) ([]ConnectorBundle, error) {
	accounts, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ConnectorBundle, 0, len(accounts))
	for _, account := range accounts {
		if len(account.Domains) == 0 {
			continue
		}
		bundle, ok, err := s.connectorBundle(ctx, account)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, bundle)
		}
	}
	return out, nil
}

func (s *Service) connectorBundle(ctx context.Context, account Account) (ConnectorBundle, bool, error) {
	unlock := s.accountLocks.Lock(account.ID)
	defer unlock()

	token, err := s.decrypt(account.APITokenEnc)
	if err != nil {
		s.logger.Warn("connector bundle skipped: could not decrypt Cloudflare token", "account_id", account.ID, "error", err)
		return ConnectorBundle{}, false, nil
	}
	tunnelID := account.TunnelID
	if tunnelID == "" {
		tunnel, err := s.cf.EnsureTunnel(ctx, token, account.CFAccountID, s.tunnelName)
		if err != nil {
			s.logger.Warn("connector bundle skipped: could not ensure tunnel", "account_id", account.ID, "error", err)
			return ConnectorBundle{}, false, nil
		}
		tunnelID = tunnel.ID
		_ = s.store.UpdateAccountTunnel(ctx, account.ID, tunnel.ID, tunnel.Name)
	}
	tunnelToken, err := s.cf.TunnelToken(ctx, token, account.CFAccountID, tunnelID)
	if err != nil {
		s.logger.Warn("connector bundle skipped: could not mint tunnel token", "account_id", account.ID, "error", err)
		return ConnectorBundle{}, false, nil
	}
	networks := []string{s.ingressNetwork}
	if s.platformNetwork != "" {
		networks = append(networks, s.platformNetwork)
	}
	slugs, err := s.store.ProjectSlugsForAccount(ctx, account.ID)
	if err != nil {
		return ConnectorBundle{}, false, err
	}
	for _, slug := range slugs {
		networks = append(networks, "tc-"+slug+"-net")
	}
	routes := make([]ConnectorRoute, 0)
	for _, domain := range account.Domains {
		for _, route := range domain.Routes {
			if route.State == "removing" {
				continue
			}
			routes = append(routes, ConnectorRoute{Hostname: route.Hostname, Target: route.Target})
		}
	}
	return ConnectorBundle{
		AccountID:   account.ID,
		CFAccountID: account.CFAccountID,
		AccountName: account.Name,
		TunnelID:    tunnelID,
		TunnelName:  account.TunnelName,
		Token:       tunnelToken,
		Networks:    networks,
		Routes:      routes,
	}, true, nil
}
