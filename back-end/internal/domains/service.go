package domains

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"tinycloud/backend/internal/cloudflare"
	"tinycloud/backend/internal/leader"
	"tinycloud/backend/internal/secrets"
)

const (
	usageCacheTTL   = 60 * time.Second
	maxUsageDays    = 30
	usageQueryLimit = 15 * time.Second
)

var (
	ErrInvalidDomain    = errors.New("invalid domain")
	ErrInvalidSubdomain = errors.New("invalid subdomain")
	ErrTokenRequired    = errors.New("a Cloudflare API token is required")
	ErrZoneInactive     = errors.New("cloudflare zone is not active")
	ErrDNSConflict      = errors.New("hostname already has a conflicting DNS record")
)

type ConnectorStatus struct {
	Running   bool       `json:"running"`
	StartedAt *time.Time `json:"started_at,omitempty"`
	Error     string     `json:"error,omitempty"`
}

type Service struct {
	store           *Store
	cf              *cloudflare.Client
	cipher          *secrets.Cipher
	mainTarget      string
	tunnelName      string
	ingressNetwork  string
	platformNetwork string
	logger          *slog.Logger

	// accountLocks serializes Cloudflare mutations per account. Operations on
	// different accounts proceed in parallel and no lock is held while
	// serving unrelated requests.
	accountLocks *keyedMutex

	usageMu    sync.Mutex
	usageCache map[int]usageCacheEntry

	analyticsMu    sync.Mutex
	analyticsCache map[string]analyticsCacheEntry

	requestsMu    sync.Mutex
	requestsCache map[string]requestsCacheEntry
}

type LinkParams struct {
	Domain    string
	Subdomain string
	APIToken  string
}

type LinkResult struct {
	Account  Account  `json:"account"`
	Domain   Domain   `json:"domain"`
	Warnings []string `json:"warnings"`
}

type UsageTotals struct {
	Requests int64 `json:"requests"`
	Bytes    int64 `json:"bytes"`
	Visits   int64 `json:"visits"`
}

type UsageSeriesPoint struct {
	Day      string `json:"day"`
	Requests int64  `json:"requests"`
	Bytes    int64  `json:"bytes"`
	Visits   int64  `json:"visits"`
}

type RouteUsage struct {
	DomainID   string `json:"domain_id"`
	DomainName string `json:"domain_name"`
	Hostname   string `json:"hostname"`
	Kind       string `json:"kind"`
	Requests   int64  `json:"requests"`
	Bytes      int64  `json:"bytes"`
	Visits     int64  `json:"visits"`
}

type Usage struct {
	Days        int                `json:"days"`
	GeneratedAt time.Time          `json:"generated_at"`
	Totals      UsageTotals        `json:"totals"`
	Series      []UsageSeriesPoint `json:"series"`
	Routes      []RouteUsage       `json:"routes"`
	Warnings    []string           `json:"warnings"`
}

type usageCacheEntry struct {
	expires time.Time
	usage   Usage
}

func NewService(
	store *Store,
	cf *cloudflare.Client,
	cipher *secrets.Cipher,
	mainTarget string,
	tunnelName string,
	ingressNetwork string,
	platformNetwork string,
	logger *slog.Logger,
) *Service {
	return &Service{
		store:           store,
		cf:              cf,
		cipher:          cipher,
		mainTarget:      mainTarget,
		tunnelName:      tunnelName,
		ingressNetwork:  ingressNetwork,
		platformNetwork: platformNetwork,
		logger:          logger,
		accountLocks:    &keyedMutex{locks: make(map[string]*keyedLock)},
		usageCache:      make(map[int]usageCacheEntry),
		analyticsCache:  make(map[string]analyticsCacheEntry),
		requestsCache:   make(map[string]requestsCacheEntry),
	}
}

// MainHostname returns the public hostname of the main app route, or an empty
// string when no domain is linked yet.
func (s *Service) MainHostname(ctx context.Context) (string, error) {
	return s.store.MainHostname(ctx)
}

func (s *Service) List(ctx context.Context) ([]Account, error) {
	accounts, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range accounts {
		status, err := s.store.ConnectorStatus(ctx, accounts[i].ID)
		if err == nil {
			accounts[i].Connector = status
		}
	}
	return accounts, nil
}

func (s *Service) Link(ctx context.Context, params LinkParams) (LinkResult, error) {
	domainName, err := NormalizeDomain(params.Domain)
	if err != nil {
		return LinkResult{}, fmt.Errorf("%w: %v", ErrInvalidDomain, err)
	}
	subdomain, err := NormalizeSubdomain(params.Subdomain)
	if err != nil {
		return LinkResult{}, fmt.Errorf("%w: %v", ErrInvalidSubdomain, err)
	}
	hostname, err := BuildHostname(domainName, subdomain)
	if err != nil {
		return LinkResult{}, fmt.Errorf("%w: %v", ErrInvalidDomain, err)
	}

	zone, token, tokenProvided, err := s.resolveZone(ctx, strings.TrimSpace(params.APIToken), domainName)
	if err != nil {
		return LinkResult{}, err
	}
	unlock := s.accountLocks.Lock(zone.Account.ID)
	defer unlock()
	if zone.Status != "active" {
		return LinkResult{}, fmt.Errorf("%w: %s is %s", ErrZoneInactive, zone.Name, zone.Status)
	}

	if existing, err := s.store.DomainByZoneID(ctx, zone.ID); err == nil {
		return LinkResult{}, fmt.Errorf("%w: %s", ErrDomainTaken, existing.Name)
	} else if !errors.Is(err, ErrNotFound) {
		return LinkResult{}, err
	}
	if taken, err := s.store.HostnameExists(ctx, hostname); err != nil {
		return LinkResult{}, err
	} else if taken {
		return LinkResult{}, fmt.Errorf("%w: %s", ErrHostnameTaken, hostname)
	}

	account, accountErr := s.store.AccountByCFID(ctx, zone.Account.ID)
	accountExists := accountErr == nil
	if accountErr != nil && !errors.Is(accountErr, ErrAccountNotFound) {
		return LinkResult{}, accountErr
	}

	tunnel, err := s.cf.EnsureTunnel(ctx, token, zone.Account.ID, s.tunnelName)
	if err != nil {
		return LinkResult{}, err
	}
	tunnelTarget := tunnel.ID + ".cfargotunnel.com"

	var dnsRecordID string
	createdDNS := false
	record, err := s.cf.FindDNSRecord(ctx, token, zone.ID, hostname)
	if err != nil {
		return LinkResult{}, err
	}
	if record != nil {
		if !strings.EqualFold(record.Type, "CNAME") ||
			!strings.EqualFold(record.Content, tunnelTarget) ||
			!record.Proxied {
			return LinkResult{}, fmt.Errorf(
				"%w: %s already has a %s record pointing to %s",
				ErrDNSConflict, hostname, record.Type, record.Content,
			)
		}
		dnsRecordID = record.ID
	} else {
		created, err := s.cf.CreateCNAME(ctx, token, zone.ID, hostname, tunnelTarget)
		if err != nil {
			return LinkResult{}, err
		}
		dnsRecordID = created.ID
		createdDNS = true
	}

	cleanupDNS := func() {
		if !createdDNS {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		if err := s.cf.DeleteDNSRecord(cleanupCtx, token, zone.ID, dnsRecordID); err != nil {
			s.logger.Warn("domain link cleanup could not delete DNS record", "hostname", hostname, "error", err)
		}
	}

	var tokenEnc []byte
	if tokenProvided {
		tokenEnc, err = s.cipher.Encrypt(token)
		if err != nil {
			cleanupDNS()
			return LinkResult{}, err
		}
	}

	accountName := strings.TrimSpace(zone.Account.Name)
	if accountName == "" {
		accountName = zone.Name
	}
	if accountExists {
		if err := s.store.UpdateAccount(ctx, account.ID, accountName, tokenEnc, tunnel.ID, tunnel.Name); err != nil {
			cleanupDNS()
			return LinkResult{}, err
		}
	} else {
		if tokenEnc == nil {
			tokenEnc, err = s.cipher.Encrypt(token)
			if err != nil {
				cleanupDNS()
				return LinkResult{}, err
			}
		}
		account, err = s.store.CreateAccount(ctx, zone.Account.ID, accountName, tokenEnc, tunnel.ID, tunnel.Name)
		if err != nil {
			cleanupDNS()
			_ = s.cf.DeleteTunnel(context.Background(), token, zone.Account.ID, tunnel.ID)
			return LinkResult{}, err
		}
	}

	domain, err := s.store.CreateDomainWithMainRoute(
		ctx, account.ID, zone.ID, zone.Name, hostname, s.mainTarget, dnsRecordID,
	)
	if err != nil {
		cleanupDNS()
		if !accountExists {
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			if delErr := s.store.DeleteAccount(cleanupCtx, account.ID); delErr != nil {
				s.logger.Error("domain link cleanup could not delete account", "account_id", account.ID, "error", delErr)
			}
			if delErr := s.cf.DeleteTunnel(cleanupCtx, token, zone.Account.ID, tunnel.ID); delErr != nil {
				s.logger.Warn("domain link cleanup could not delete tunnel", "tunnel_id", tunnel.ID, "error", delErr)
			}
			cancel()
		}
		return LinkResult{}, err
	}

	// Undo the domain row and, when the account already existed, re-publish
	// ingress without it: the failed sync may have left the new hostname
	// pointing at a route that no longer exists.
	cleanupDomain := func() {
		cleanupDNS()
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if delErr := s.store.DeleteDomain(cleanupCtx, domain.ID); delErr != nil {
			s.logger.Error("domain link cleanup could not delete domain", "domain_id", domain.ID, "error", delErr)
		}
		if !accountExists {
			if delErr := s.store.DeleteAccount(cleanupCtx, account.ID); delErr != nil {
				s.logger.Error("domain link cleanup could not delete account", "account_id", account.ID, "error", delErr)
			}
			if delErr := s.cf.DeleteTunnel(cleanupCtx, token, zone.Account.ID, tunnel.ID); delErr != nil {
				s.logger.Warn("domain link cleanup could not delete tunnel", "tunnel_id", tunnel.ID, "error", delErr)
			}
			return
		}
		s.repairAccount(ctx, account.ID, token)
	}

	refreshed, err := s.store.AccountByID(ctx, account.ID)
	if err != nil {
		cleanupDomain()
		return LinkResult{}, err
	}

	warnings, err := s.syncAccount(ctx, refreshed, token)
	if err != nil {
		cleanupDomain()
		return LinkResult{}, err
	}

	s.invalidateUsage()
	refreshed, err = s.store.AccountByID(ctx, account.ID)
	if err != nil {
		return LinkResult{}, err
	}
	refreshed.Connector, _ = s.store.ConnectorStatus(ctx, refreshed.ID)
	domain, _ = findDomain(refreshed, domain.ID)
	s.logger.Info("domain linked", "domain", zone.Name, "hostname", hostname, "account_id", account.ID)
	return LinkResult{Account: refreshed, Domain: domain, Warnings: warnings}, nil
}

func (s *Service) Sync(ctx context.Context, domainID string) (LinkResult, error) {
	domain, err := s.store.DomainByID(ctx, domainID)
	if err != nil {
		return LinkResult{}, err
	}
	account, err := s.store.AccountByID(ctx, domain.AccountID)
	if err != nil {
		return LinkResult{}, err
	}
	unlock := s.accountLocks.Lock(account.ID)
	defer unlock()
	token, err := s.decrypt(account.APITokenEnc)
	if err != nil {
		return LinkResult{}, err
	}

	warnings, err := s.syncAccount(ctx, account, token)
	if err != nil {
		return LinkResult{}, err
	}
	s.invalidateUsage()
	refreshed, err := s.store.AccountByID(ctx, account.ID)
	if err != nil {
		return LinkResult{}, err
	}
	refreshed.Connector, _ = s.store.ConnectorStatus(ctx, refreshed.ID)
	domain, _ = findDomain(refreshed, domainID)
	return LinkResult{Account: refreshed, Domain: domain, Warnings: warnings}, nil
}

func (s *Service) Unlink(ctx context.Context, domainID string) error {
	domain, err := s.store.DomainByID(ctx, domainID)
	if err != nil {
		return err
	}
	account, err := s.store.AccountByID(ctx, domain.AccountID)
	if err != nil {
		return err
	}
	unlock := s.accountLocks.Lock(account.ID)
	defer unlock()
	token, err := s.decrypt(account.APITokenEnc)
	if err != nil {
		return err
	}

	lastDomain := len(account.Domains) == 1
	if !lastDomain {
		if err := s.cf.PutIngress(ctx, token, account.CFAccountID, account.TunnelID, ingressRules(account, domain.ID)); err != nil {
			return err
		}
	}

	for _, route := range domain.Routes {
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
	}

	if lastDomain && account.TunnelID != "" {
		if err := s.deleteTunnelWithRetry(ctx, token, account); err != nil {
			return err
		}
	}
	if err := s.store.DeleteDomain(ctx, domain.ID); err != nil {
		return err
	}
	if lastDomain {
		if err := s.store.DeleteAccount(ctx, account.ID); err != nil {
			return err
		}
	}
	s.invalidateUsage()
	s.logger.Info("domain unlinked", "domain", domain.Name, "account_id", account.ID)
	return nil
}

// Reconcile repairs Cloudflare state after a restart: it re-applies ingress,
// re-points DNS records at the stored tunnel and applies ingress. Connectors
// are reconciled by the deployer from connector_instances and Cloudflare.
func (s *Service) Reconcile(ctx context.Context) {
	accounts, err := s.store.List(ctx)
	if err != nil {
		s.logger.Error("domain reconcile failed to list accounts", "error", err)
		return
	}
	for _, account := range accounts {
		if len(account.Domains) == 0 {
			continue
		}
		s.reconcileAccount(ctx, account)
	}
}

// ReconcileLoop keeps ingress and DNS in sync while the API is running, not
// just at startup.
func (s *Service) ReconcileLoop(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	leader.RunOnce(ctx, s.store.Pool(), leader.KeyDomainReconcile, s.logger, s.Reconcile)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			leader.RunOnce(ctx, s.store.Pool(), leader.KeyDomainReconcile, s.logger, s.Reconcile)
		}
	}
}

func (s *Service) reconcileAccount(ctx context.Context, account Account) {
	unlock := s.accountLocks.Lock(account.ID)
	defer unlock()

	accountCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	token, err := s.decrypt(account.APITokenEnc)
	if err != nil {
		s.logger.Error("domain reconcile could not decrypt token", "account_id", account.ID, "error", err)
		return
	}
	warnings, err := s.syncAccount(accountCtx, account, token)
	if err != nil {
		s.logger.Error("domain reconcile failed", "account_id", account.ID, "error", err)
		return
	}
	for _, warning := range warnings {
		s.logger.Warn("domain reconcile warning", "account_id", account.ID, "warning", warning)
	}
}

func (s *Service) syncAccount(ctx context.Context, account Account, token string) ([]string, error) {
	tunnel, err := s.cf.EnsureTunnel(ctx, token, account.CFAccountID, s.tunnelName)
	if err != nil {
		return nil, err
	}
	if tunnel.ID != account.TunnelID || tunnel.Name != account.TunnelName {
		if err := s.store.UpdateAccountTunnel(ctx, account.ID, tunnel.ID, tunnel.Name); err != nil {
			return nil, err
		}
		account.TunnelID = tunnel.ID
		account.TunnelName = tunnel.Name
	}

	if err := s.cf.PutIngress(ctx, token, account.CFAccountID, tunnel.ID, ingressRules(account, "")); err != nil {
		return nil, err
	}

	expected := tunnel.ID + ".cfargotunnel.com"
	for _, domain := range account.Domains {
		for _, route := range domain.Routes {
			// Routes marked removing are already out of the ingress. Their DNS
			// record is deleted by the caller; recreating or updating it here
			// would keep stale hostnames alive forever.
			if route.State == "removing" {
				continue
			}
			record, err := s.cf.FindDNSRecord(ctx, token, domain.ZoneID, route.Hostname)
			if err != nil {
				return nil, err
			}
			if record == nil {
				created, err := s.cf.CreateCNAME(ctx, token, domain.ZoneID, route.Hostname, expected)
				if err != nil {
					return nil, err
				}
				if err := s.store.UpdateRouteDNS(ctx, route.ID, created.ID); err != nil {
					return nil, err
				}
				continue
			}
			if !strings.EqualFold(record.Type, "CNAME") {
				return nil, fmt.Errorf("%w: %s has an existing %s record", ErrDNSConflict, route.Hostname, record.Type)
			}
			if !strings.EqualFold(record.Content, expected) || !record.Proxied {
				if !strings.EqualFold(record.Content, expected) &&
					!strings.HasSuffix(strings.ToLower(record.Content), ".cfargotunnel.com") {
					return nil, fmt.Errorf("%w: %s points to %s", ErrDNSConflict, route.Hostname, record.Content)
				}
				updated, err := s.cf.UpdateCNAME(ctx, token, domain.ZoneID, record.ID, route.Hostname, expected)
				if err != nil {
					return nil, err
				}
				if err := s.store.UpdateRouteDNS(ctx, route.ID, updated.ID); err != nil {
					return nil, err
				}
			} else if record.ID != route.DNSRecordID {
				if err := s.store.UpdateRouteDNS(ctx, route.ID, record.ID); err != nil {
					return nil, err
				}
			}
		}
	}

	return []string{}, nil
}

func (s *Service) resolveZone(ctx context.Context, tokenInput, domainName string) (cloudflare.Zone, string, bool, error) {
	if tokenInput != "" {
		zone, err := s.cf.ZoneByName(ctx, tokenInput, domainName)
		if err != nil {
			return cloudflare.Zone{}, "", false, fmt.Errorf("could not read zone %s: %w", domainName, err)
		}
		return zone, tokenInput, true, nil
	}

	accounts, err := s.store.List(ctx)
	if err != nil {
		return cloudflare.Zone{}, "", false, err
	}
	var lastErr error
	for _, account := range accounts {
		token, err := s.decrypt(account.APITokenEnc)
		if err != nil {
			lastErr = err
			continue
		}
		zone, err := s.cf.ZoneByName(ctx, token, domainName)
		if err != nil {
			lastErr = err
			continue
		}
		return zone, token, false, nil
	}
	if lastErr != nil {
		return cloudflare.Zone{}, "", false, fmt.Errorf(
			"%w: no stored token can access %s; enter an API token for this domain",
			ErrTokenRequired, domainName,
		)
	}
	return cloudflare.Zone{}, "", false, fmt.Errorf(
		"%w: enter a Cloudflare API token for %s", ErrTokenRequired, domainName,
	)
}

func (s *Service) Usage(ctx context.Context, days int) (Usage, error) {
	if days < 1 || days > maxUsageDays {
		return Usage{}, fmt.Errorf("days must be between 1 and %d", maxUsageDays)
	}

	now := time.Now().UTC()
	s.usageMu.Lock()
	if cached, ok := s.usageCache[days]; ok && now.Before(cached.expires) {
		s.usageMu.Unlock()
		return cached.usage, nil
	}
	s.usageMu.Unlock()

	accounts, err := s.store.List(ctx)
	if err != nil {
		return Usage{}, err
	}

	startDay := startOfDayUTC(now).AddDate(0, 0, -(days - 1))
	series := make([]UsageSeriesPoint, 0, days)
	seriesIndex := make(map[string]int, days)
	for i := 0; i < days; i++ {
		day := startDay.AddDate(0, 0, i).Format("2006-01-02")
		seriesIndex[day] = len(series)
		series = append(series, UsageSeriesPoint{Day: day})
	}

	routes := make([]RouteUsage, 0)
	routeIndex := make(map[string]int)
	for _, account := range accounts {
		for _, domain := range account.Domains {
			for _, route := range domain.Routes {
				routeIndex[route.Hostname] = len(routes)
				routes = append(routes, RouteUsage{
					DomainID:   domain.ID,
					DomainName: domain.Name,
					Hostname:   route.Hostname,
					Kind:       route.Kind,
				})
			}
		}
	}

	warnings := make([]string, 0)
	seenWarnings := make(map[string]bool)
	addWarning := func(message string) {
		if !seenWarnings[message] {
			seenWarnings[message] = true
			warnings = append(warnings, message)
		}
	}

	var totals UsageTotals
	for _, account := range accounts {
		if len(account.Domains) == 0 {
			continue
		}
		token, err := s.decrypt(account.APITokenEnc)
		if err != nil {
			addWarning(fmt.Sprintf("Usage for %s is unavailable: the stored API token could not be decrypted.", account.Name))
			continue
		}
		for _, domain := range account.Domains {
			hostnames := make([]string, 0, len(domain.Routes))
			for _, route := range domain.Routes {
				hostnames = append(hostnames, route.Hostname)
			}
			if len(hostnames) == 0 {
				continue
			}
			queryCtx, cancel := context.WithTimeout(ctx, usageQueryLimit)
			groups, err := s.cf.ZoneUsage(queryCtx, token, domain.ZoneID, hostnames, startDay, now)
			cancel()
			if err != nil {
				if cloudflare.IsAnalyticsUnauthorized(err) {
					addWarning(fmt.Sprintf(
						"Cloudflare analytics permission is missing for %s. Add the Analytics Read permission to the API token to see traffic.",
						account.Name,
					))
				} else {
					addWarning(fmt.Sprintf("Usage for %s could not be loaded: %v", domain.Name, err))
				}
				continue
			}
			for _, group := range groups {
				index, ok := routeIndex[group.Hostname]
				if !ok {
					continue
				}
				routes[index].Requests += group.Requests
				routes[index].Bytes += group.Bytes
				routes[index].Visits += group.Visits
				totals.Requests += group.Requests
				totals.Bytes += group.Bytes
				totals.Visits += group.Visits
				if pos, ok := seriesIndex[group.Hour.UTC().Format("2006-01-02")]; ok {
					series[pos].Requests += group.Requests
					series[pos].Bytes += group.Bytes
					series[pos].Visits += group.Visits
				}
			}
		}
	}

	usage := Usage{
		Days:        days,
		GeneratedAt: time.Now().UTC(),
		Totals:      totals,
		Series:      series,
		Routes:      routes,
		Warnings:    warnings,
	}
	s.usageMu.Lock()
	s.usageCache[days] = usageCacheEntry{expires: time.Now().Add(usageCacheTTL), usage: usage}
	s.usageMu.Unlock()
	return usage, nil
}

func (s *Service) invalidateUsage() {
	s.usageMu.Lock()
	s.usageCache = make(map[int]usageCacheEntry)
	s.usageMu.Unlock()
	s.analyticsMu.Lock()
	s.analyticsCache = make(map[string]analyticsCacheEntry)
	s.analyticsMu.Unlock()
	s.requestsMu.Lock()
	s.requestsCache = make(map[string]requestsCacheEntry)
	s.requestsMu.Unlock()
}

func (s *Service) decrypt(encrypted []byte) (string, error) {
	if len(encrypted) == 0 {
		return "", errors.New("stored Cloudflare API token is empty")
	}
	token, err := s.cipher.Decrypt(encrypted)
	if err != nil {
		return "", fmt.Errorf("decrypt Cloudflare API token: %w", err)
	}
	return token, nil
}

// repairAccount re-publishes ingress after a failed Link cleanup. It is
// detached from the request context because the cleanup still matters when the
// client is gone, and it retries a few times before giving up. The caller must
// hold the account lock.
func (s *Service) repairAccount(ctx context.Context, accountID, token string) {
	repairCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	for attempt := 1; attempt <= 3; attempt++ {
		account, err := s.store.AccountByID(repairCtx, accountID)
		if err != nil {
			s.logger.Error("domain link cleanup could not reload account", "account_id", accountID, "error", err)
			return
		}
		if _, err := s.syncAccount(repairCtx, account, token); err == nil {
			return
		} else {
			s.logger.Warn("domain link cleanup could not repair ingress", "account_id", accountID, "attempt", attempt, "error", err)
		}
		if !sleepContext(repairCtx, time.Second) {
			return
		}
	}
	s.logger.Error("domain link cleanup left ingress unrepaired", "account_id", accountID)
}

func (s *Service) deleteTunnelWithRetry(ctx context.Context, token string, account Account) error {
	var lastErr error
	for attempt := 0; attempt < 5; attempt++ {
		err := s.cf.DeleteTunnel(ctx, token, account.CFAccountID, account.TunnelID)
		if err == nil {
			return nil
		}
		lastErr = err
		if errors.Is(err, cloudflare.ErrUnauthorized) {
			return err
		}
		if attempt < 4 {
			if !sleepContext(ctx, 2*time.Second) {
				return ctx.Err()
			}
		}
	}
	return lastErr
}

func ingressRules(account Account, excludeDomainID string) []cloudflare.IngressRule {
	rules := make([]cloudflare.IngressRule, 0)
	for _, domain := range account.Domains {
		if domain.ID == excludeDomainID {
			continue
		}
		for _, route := range domain.Routes {
			if route.State == "removing" {
				continue
			}
			rules = append(rules, cloudflare.IngressRule{
				Hostname: route.Hostname,
				Service:  route.Target,
			})
		}
	}
	return rules
}

func findDomain(account Account, domainID string) (Domain, bool) {
	for _, domain := range account.Domains {
		if domain.ID == domainID {
			return domain, true
		}
	}
	return Domain{}, false
}

func startOfDayUTC(value time.Time) time.Time {
	year, month, day := value.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// keyedMutex serializes work per key (a Cloudflare account) without a global
// lock. Entries are removed when the last user finishes.
type keyedMutex struct {
	mu    sync.Mutex
	locks map[string]*keyedLock
}

type keyedLock struct {
	mu   sync.Mutex
	refs int
}

func (k *keyedMutex) Lock(key string) func() {
	k.mu.Lock()
	lock := k.locks[key]
	if lock == nil {
		lock = &keyedLock{}
		k.locks[key] = lock
	}
	lock.refs++
	k.mu.Unlock()

	lock.mu.Lock()
	return func() {
		lock.mu.Unlock()
		k.mu.Lock()
		lock.refs--
		if lock.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

func sleepContext(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// ProjectRoutes lists the public routes a project currently owns.
func (s *Service) ProjectRoutes(ctx context.Context, projectID string) ([]Route, error) {
	return s.store.ProjectRoutes(ctx, projectID)
}
