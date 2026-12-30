package domains

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNotFound        = errors.New("domain not found")
	ErrAccountNotFound = errors.New("cloudflare account not found")
	ErrDomainTaken     = errors.New("domain is already linked")
	ErrHostnameTaken   = errors.New("hostname is already linked")
)

type Account struct {
	ID          string          `json:"id"`
	CFAccountID string          `json:"cf_account_id"`
	Name        string          `json:"name"`
	TunnelID    string          `json:"tunnel_id,omitempty"`
	TunnelName  string          `json:"tunnel_name,omitempty"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
	Domains     []Domain        `json:"domains"`
	Connector   ConnectorStatus `json:"connector"`

	// APITokenEnc is the AES-GCM ciphertext. It is never serialized.
	APITokenEnc []byte `json:"-"`
}

type Domain struct {
	ID        string    `json:"id"`
	AccountID string    `json:"account_id"`
	ZoneID    string    `json:"zone_id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	Routes    []Route   `json:"routes"`
}

type Route struct {
	ID           string    `json:"id"`
	DomainID     string    `json:"domain_id"`
	Hostname     string    `json:"hostname"`
	Kind         string    `json:"kind"`
	Target       string    `json:"target"`
	DNSRecordID  string    `json:"dns_record_id"`
	ProjectID    string    `json:"project_id,omitempty"`
	DeploymentID string    `json:"deployment_id,omitempty"`
	Service      string    `json:"service,omitempty"`
	State        string    `json:"state"`
	CreatedAt    time.Time `json:"created_at"`
}

type Store struct {
	db *pgxpool.Pool
}

func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// Pool exposes the underlying connection pool for singleton background loops.
func (s *Store) Pool() *pgxpool.Pool {
	return s.db
}

func (s *Store) List(ctx context.Context) ([]Account, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, cf_account_id, name, api_token_enc, tunnel_id, tunnel_name, created_at, updated_at
		FROM cloudflare_accounts
		ORDER BY lower(name), created_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	accounts := make([]Account, 0)
	index := make(map[string]int)
	for rows.Next() {
		var account Account
		if err := rows.Scan(
			&account.ID, &account.CFAccountID, &account.Name, &account.APITokenEnc,
			&account.TunnelID, &account.TunnelName, &account.CreatedAt, &account.UpdatedAt,
		); err != nil {
			return nil, err
		}
		account.Domains = make([]Domain, 0)
		index[account.ID] = len(accounts)
		accounts = append(accounts, account)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return accounts, nil
	}

	domainRows, err := s.db.Query(ctx, `
		SELECT id, account_id, zone_id, name, created_at
		FROM domains
		ORDER BY lower(name)`)
	if err != nil {
		return nil, err
	}
	defer domainRows.Close()

	domainIndex := make(map[string]int)
	for domainRows.Next() {
		var domain Domain
		if err := domainRows.Scan(&domain.ID, &domain.AccountID, &domain.ZoneID, &domain.Name, &domain.CreatedAt); err != nil {
			return nil, err
		}
		domain.Routes = make([]Route, 0)
		if pos, ok := index[domain.AccountID]; ok {
			domainIndex[domain.ID] = pos
			accounts[pos].Domains = append(accounts[pos].Domains, domain)
		}
	}
	if err := domainRows.Err(); err != nil {
		return nil, err
	}

	routeRows, err := s.db.Query(ctx, `
		SELECT id, domain_id, hostname, kind, target, dns_record_id, COALESCE(project_id::text, ''), COALESCE(deployment_id::text, ''), service, state, created_at
		FROM domain_routes
		ORDER BY lower(hostname)`)
	if err != nil {
		return nil, err
	}
	defer routeRows.Close()

	for routeRows.Next() {
		var route Route
		if err := routeRows.Scan(
			&route.ID, &route.DomainID, &route.Hostname, &route.Kind,
			&route.Target, &route.DNSRecordID, &route.ProjectID, &route.DeploymentID,
			&route.Service, &route.State, &route.CreatedAt,
		); err != nil {
			return nil, err
		}
		pos, ok := domainIndex[route.DomainID]
		if !ok {
			continue
		}
		for i := range accounts[pos].Domains {
			if accounts[pos].Domains[i].ID == route.DomainID {
				accounts[pos].Domains[i].Routes = append(accounts[pos].Domains[i].Routes, route)
				break
			}
		}
	}
	return accounts, routeRows.Err()
}

func (s *Store) AccountByID(ctx context.Context, id string) (Account, error) {
	var account Account
	err := s.db.QueryRow(ctx, `
		SELECT id, cf_account_id, name, api_token_enc, tunnel_id, tunnel_name, created_at, updated_at
		FROM cloudflare_accounts WHERE id = $1`, id,
	).Scan(
		&account.ID, &account.CFAccountID, &account.Name, &account.APITokenEnc,
		&account.TunnelID, &account.TunnelName, &account.CreatedAt, &account.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}
	if err != nil {
		return Account{}, err
	}
	if err := s.loadAccountTree(ctx, &account); err != nil {
		return Account{}, err
	}
	return account, nil
}

func (s *Store) AccountByCFID(ctx context.Context, cfAccountID string) (Account, error) {
	var account Account
	err := s.db.QueryRow(ctx, `
		SELECT id, cf_account_id, name, api_token_enc, tunnel_id, tunnel_name, created_at, updated_at
		FROM cloudflare_accounts WHERE cf_account_id = $1`, cfAccountID,
	).Scan(
		&account.ID, &account.CFAccountID, &account.Name, &account.APITokenEnc,
		&account.TunnelID, &account.TunnelName, &account.CreatedAt, &account.UpdatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}
	if err != nil {
		return Account{}, err
	}
	if err := s.loadAccountTree(ctx, &account); err != nil {
		return Account{}, err
	}
	return account, nil
}

func (s *Store) loadAccountTree(ctx context.Context, account *Account) error {
	account.Domains = make([]Domain, 0)

	domainRows, err := s.db.Query(ctx, `
		SELECT id, account_id, zone_id, name, created_at
		FROM domains WHERE account_id = $1
		ORDER BY lower(name)`, account.ID)
	if err != nil {
		return err
	}
	defer domainRows.Close()

	index := make(map[string]int)
	for domainRows.Next() {
		var domain Domain
		if err := domainRows.Scan(&domain.ID, &domain.AccountID, &domain.ZoneID, &domain.Name, &domain.CreatedAt); err != nil {
			return err
		}
		domain.Routes = make([]Route, 0)
		index[domain.ID] = len(account.Domains)
		account.Domains = append(account.Domains, domain)
	}
	if err := domainRows.Err(); err != nil {
		return err
	}

	routeRows, err := s.db.Query(ctx, `
		SELECT r.id, r.domain_id, r.hostname, r.kind, r.target, r.dns_record_id, COALESCE(r.project_id::text, ''), COALESCE(r.deployment_id::text, ''), r.service, r.state, r.created_at
		FROM domain_routes r
		JOIN domains d ON d.id = r.domain_id
		WHERE d.account_id = $1
		ORDER BY lower(r.hostname)`, account.ID)
	if err != nil {
		return err
	}
	defer routeRows.Close()

	for routeRows.Next() {
		var route Route
		if err := routeRows.Scan(
			&route.ID, &route.DomainID, &route.Hostname, &route.Kind,
			&route.Target, &route.DNSRecordID, &route.ProjectID, &route.DeploymentID,
			&route.Service, &route.State, &route.CreatedAt,
		); err != nil {
			return err
		}
		if pos, ok := index[route.DomainID]; ok {
			account.Domains[pos].Routes = append(account.Domains[pos].Routes, route)
		}
	}
	return routeRows.Err()
}

func (s *Store) DomainByID(ctx context.Context, id string) (Domain, error) {
	var domain Domain
	err := s.db.QueryRow(ctx, `
		SELECT id, account_id, zone_id, name, created_at
		FROM domains WHERE id = $1`, id,
	).Scan(&domain.ID, &domain.AccountID, &domain.ZoneID, &domain.Name, &domain.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Domain{}, ErrNotFound
	}
	if err != nil {
		return Domain{}, err
	}
	domain.Routes = make([]Route, 0)
	rows, err := s.db.Query(ctx, `
		SELECT id, domain_id, hostname, kind, target, dns_record_id, COALESCE(project_id::text, ''), COALESCE(deployment_id::text, ''), service, state, created_at
		FROM domain_routes WHERE domain_id = $1
		ORDER BY lower(hostname)`, id)
	if err != nil {
		return Domain{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var route Route
		if err := rows.Scan(
			&route.ID, &route.DomainID, &route.Hostname, &route.Kind,
			&route.Target, &route.DNSRecordID, &route.ProjectID, &route.DeploymentID,
			&route.Service, &route.State, &route.CreatedAt,
		); err != nil {
			return Domain{}, err
		}
		domain.Routes = append(domain.Routes, route)
	}
	return domain, rows.Err()
}

func (s *Store) DomainByZoneID(ctx context.Context, zoneID string) (Domain, error) {
	var domain Domain
	err := s.db.QueryRow(ctx, `
		SELECT id, account_id, zone_id, name, created_at
		FROM domains WHERE zone_id = $1`, zoneID,
	).Scan(&domain.ID, &domain.AccountID, &domain.ZoneID, &domain.Name, &domain.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Domain{}, ErrNotFound
	}
	return domain, err
}

func (s *Store) HostnameExists(ctx context.Context, hostname string) (bool, error) {
	var exists bool
	err := s.db.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM domain_routes WHERE lower(hostname) = lower($1))`, hostname,
	).Scan(&exists)
	return exists, err
}

// MainHostname returns the oldest active hostname of the main app route. It is
// the public address of this instance once an administrator links a domain.
func (s *Store) MainHostname(ctx context.Context) (string, error) {
	var hostname string
	err := s.db.QueryRow(ctx, `
		SELECT hostname FROM domain_routes
		WHERE kind = 'main' AND state = 'active'
		ORDER BY created_at ASC, hostname ASC
		LIMIT 1`).Scan(&hostname)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return hostname, err
}

func (s *Store) CreateAccount(ctx context.Context, cfAccountID, name string, tokenEnc []byte, tunnelID, tunnelName string) (Account, error) {
	account := Account{
		ID:          uuid.NewString(),
		CFAccountID: cfAccountID,
		Name:        name,
		TunnelID:    tunnelID,
		TunnelName:  tunnelName,
		APITokenEnc: tokenEnc,
		Domains:     make([]Domain, 0),
	}
	err := s.db.QueryRow(ctx, `
		INSERT INTO cloudflare_accounts (id, cf_account_id, name, api_token_enc, tunnel_id, tunnel_name)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at, updated_at`,
		account.ID, account.CFAccountID, account.Name, account.APITokenEnc, account.TunnelID, account.TunnelName,
	).Scan(&account.CreatedAt, &account.UpdatedAt)
	if err != nil {
		return Account{}, err
	}
	return account, nil
}

// UpdateAccount updates metadata and, when tokenEnc is non-nil, replaces the
// stored API token.
func (s *Store) UpdateAccount(ctx context.Context, id, name string, tokenEnc []byte, tunnelID, tunnelName string) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE cloudflare_accounts
		SET name = $2,
		    api_token_enc = COALESCE($3, api_token_enc),
		    tunnel_id = $4,
		    tunnel_name = $5,
		    updated_at = now()
		WHERE id = $1`,
		id, name, tokenEnc, tunnelID, tunnelName,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrAccountNotFound
	}
	return nil
}

func (s *Store) UpdateAccountTunnel(ctx context.Context, id, tunnelID, tunnelName string) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE cloudflare_accounts
		SET tunnel_id = $2, tunnel_name = $3, updated_at = now()
		WHERE id = $1`, id, tunnelID, tunnelName)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrAccountNotFound
	}
	return nil
}

func (s *Store) CreateDomainWithMainRoute(ctx context.Context, accountID, zoneID, name, hostname, target, dnsRecordID string) (Domain, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return Domain{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	domain := Domain{
		ID:        uuid.NewString(),
		AccountID: accountID,
		ZoneID:    zoneID,
		Name:      name,
		Routes:    make([]Route, 0),
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO domains (id, account_id, zone_id, name)
		VALUES ($1, $2, $3, $4)
		RETURNING created_at`,
		domain.ID, domain.AccountID, domain.ZoneID, domain.Name,
	).Scan(&domain.CreatedAt); err != nil {
		return Domain{}, mapDomainConstraint(err)
	}

	route := Route{
		ID:          uuid.NewString(),
		DomainID:    domain.ID,
		Hostname:    hostname,
		Kind:        "main",
		Target:      target,
		DNSRecordID: dnsRecordID,
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO domain_routes (id, domain_id, hostname, kind, target, dns_record_id)
		VALUES ($1, $2, $3, 'main', $4, $5)
		RETURNING created_at`,
		route.ID, route.DomainID, route.Hostname, route.Target, route.DNSRecordID,
	).Scan(&route.CreatedAt); err != nil {
		return Domain{}, mapDomainConstraint(err)
	}
	domain.Routes = append(domain.Routes, route)

	if err := tx.Commit(ctx); err != nil {
		return Domain{}, err
	}
	return domain, nil
}

func (s *Store) UpdateRouteDNS(ctx context.Context, routeID, dnsRecordID string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE domain_routes SET dns_record_id = $2, updated_at = now()
		WHERE id = $1`, routeID, dnsRecordID)
	return err
}

func (s *Store) DeleteDomain(ctx context.Context, id string) error {
	tag, err := s.db.Exec(ctx, `DELETE FROM domains WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteAccount(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM cloudflare_accounts WHERE id = $1`, id)
	return err
}

func mapDomainConstraint(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return err
	}
	switch pgErr.ConstraintName {
	case "domains_zone_id_uq", "domains_name_uq":
		return ErrDomainTaken
	case "domain_routes_hostname_uq":
		return ErrHostnameTaken
	default:
		return fmt.Errorf("unique constraint %s: %w", pgErr.ConstraintName, err)
	}
}

func (s *Store) RouteByHostname(ctx context.Context, hostname string) (Route, error) {
	var route Route
	err := s.db.QueryRow(ctx, `
		SELECT id, domain_id, hostname, kind, target, dns_record_id,
		       COALESCE(project_id::text, ''), COALESCE(deployment_id::text, ''),
		       service, state, created_at
		FROM domain_routes
		WHERE lower(hostname) = lower($1)`, hostname,
	).Scan(
		&route.ID, &route.DomainID, &route.Hostname, &route.Kind,
		&route.Target, &route.DNSRecordID, &route.ProjectID, &route.DeploymentID,
		&route.Service, &route.State, &route.CreatedAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return Route{}, ErrNotFound
	}
	return route, err
}

func (s *Store) CreateServiceRoute(ctx context.Context, domainID, projectID, deploymentID, hostname, service, target string) (Route, error) {
	route := Route{
		ID:           uuid.NewString(),
		DomainID:     domainID,
		Hostname:     hostname,
		Kind:         "service",
		Target:       target,
		ProjectID:    projectID,
		DeploymentID: deploymentID,
		Service:      service,
		State:        "pending",
	}
	err := s.db.QueryRow(ctx, `
		INSERT INTO domain_routes
			(id, domain_id, hostname, kind, target, project_id, deployment_id, service, state)
		VALUES ($1, $2, $3, 'service', $4, $5, $6, $7, 'pending')
		RETURNING created_at`,
		route.ID, route.DomainID, route.Hostname, route.Target, route.ProjectID,
		route.DeploymentID, route.Service,
	).Scan(&route.CreatedAt)
	if err != nil {
		return Route{}, mapDomainConstraint(err)
	}
	return route, nil
}

func (s *Store) UpdateServiceRoute(ctx context.Context, routeID, projectID, deploymentID, service, target string) error {
	tag, err := s.db.Exec(ctx, `
		UPDATE domain_routes SET
			project_id = $2,
			deployment_id = $3,
			service = $4,
			target = $5,
			kind = 'service',
			state = 'pending',
			updated_at = now()
		WHERE id = $1`, routeID, projectID, deploymentID, service, target)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) SetRouteState(ctx context.Context, routeID, state string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE domain_routes SET state = $2, updated_at = now() WHERE id = $1`,
		routeID, state)
	return err
}

func (s *Store) ProjectRoutes(ctx context.Context, projectID string) ([]Route, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, domain_id, hostname, kind, target, dns_record_id,
		       COALESCE(project_id::text, ''), COALESCE(deployment_id::text, ''),
		       service, state, created_at
		FROM domain_routes
		WHERE project_id = $1
		ORDER BY lower(hostname)`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Route, 0)
	for rows.Next() {
		var route Route
		if err := rows.Scan(
			&route.ID, &route.DomainID, &route.Hostname, &route.Kind,
			&route.Target, &route.DNSRecordID, &route.ProjectID, &route.DeploymentID,
			&route.Service, &route.State, &route.CreatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, route)
	}
	return out, rows.Err()
}

func (s *Store) DeleteRoute(ctx context.Context, routeID string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM domain_routes WHERE id = $1`, routeID)
	return err
}

func (s *Store) ProjectSlugsForAccount(ctx context.Context, accountID string) ([]string, error) {
	rows, err := s.db.Query(ctx, `
		SELECT DISTINCT p.slug
		FROM domain_routes r
		JOIN domains d ON d.id = r.domain_id
		JOIN projects p ON p.id = r.project_id
		WHERE d.account_id = $1 AND p.deleted_at IS NULL
		ORDER BY p.slug`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var slug string
		if err := rows.Scan(&slug); err != nil {
			return nil, err
		}
		out = append(out, slug)
	}
	return out, rows.Err()
}

func (s *Store) ConnectorStatus(ctx context.Context, accountID string) (ConnectorStatus, error) {
	var state, message string
	var startedAt *time.Time
	err := s.db.QueryRow(ctx, `
		SELECT state, error, started_at FROM connector_instances WHERE account_id = $1`,
		accountID).Scan(&state, &message, &startedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ConnectorStatus{}, nil
	}
	if err != nil {
		return ConnectorStatus{}, err
	}
	return ConnectorStatus{
		Running:   state == "running",
		StartedAt: startedAt,
		Error:     message,
	}, nil
}
