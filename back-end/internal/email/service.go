package email

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"tinycloud/backend/internal/domains"
	"tinycloud/backend/internal/leader"
	"tinycloud/backend/internal/secrets"
)

const (
	notifyInterval = 30 * time.Second
	sendInterval   = 15 * time.Second
	sendLeaseTTL   = 2 * time.Minute
	sendBatch      = 10
)

var (
	ErrAPIKeyRequired = errors.New("a Resend API key is required")
	ErrSenderRequired = errors.New("a sender address is required")
	ErrDomainRequired = errors.New("set up a Resend domain first")
	ErrInvalidAddress = errors.New("invalid email address")
)

type Service struct {
	store         *Store
	cipher        *secrets.Cipher
	domains       *domains.Service
	resendBaseURL string
	publicURL     string
	fallbackURL   string
	mainHostname  func(context.Context) (string, error)
	owner         string
	logger        *slog.Logger
	now           func() time.Time
}

func NewService(store *Store, cipher *secrets.Cipher, domainService *domains.Service, resendBaseURL, publicURL, fallbackURL string, logger *slog.Logger) *Service {
	hostname, _ := os.Hostname()
	service := &Service{
		store:         store,
		cipher:        cipher,
		domains:       domainService,
		resendBaseURL: resendBaseURL,
		publicURL:     strings.TrimRight(strings.TrimSpace(publicURL), "/"),
		fallbackURL:   strings.TrimRight(strings.TrimSpace(fallbackURL), "/"),
		owner:         fmt.Sprintf("api-%s-%d", hostname, os.Getpid()),
		logger:        logger,
		now:           time.Now,
	}
	if domainService != nil {
		service.mainHostname = domainService.MainHostname
	}
	return service
}

// Run starts the notification producer and the outbox sender. The sender loop
// stays in the calling goroutine.
func (s *Service) Run(ctx context.Context) {
	go s.notifierLoop(ctx)
	s.senderLoop(ctx)
}

func (s *Service) Settings(ctx context.Context) (SettingsView, error) {
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	return settings.View(), nil
}

type ConfigureParams struct {
	Enabled     bool
	APIKey      string
	FromAddress string
	FromName    string
}

// Configure stores the Resend credentials and the sender identity. An empty
// API key keeps the stored one.
func (s *Service) Configure(ctx context.Context, userID string, params ConfigureParams) (SettingsView, error) {
	current, err := s.store.GetSettings(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	fromAddress := strings.ToLower(strings.TrimSpace(params.FromAddress))
	if fromAddress != "" && !validAddress(fromAddress) {
		return SettingsView{}, fmt.Errorf("%w: sender address", ErrInvalidAddress)
	}
	var keyEnc []byte
	if apiKey := strings.TrimSpace(params.APIKey); apiKey != "" {
		keyEnc, err = s.cipher.Encrypt(apiKey)
		if err != nil {
			return SettingsView{}, err
		}
	}
	effectiveFrom := fromAddress
	if effectiveFrom == "" {
		effectiveFrom = current.FromAddress
	}
	if params.Enabled {
		if len(keyEnc) == 0 && len(current.APIKeyEnc) == 0 {
			return SettingsView{}, ErrAPIKeyRequired
		}
		if effectiveFrom == "" {
			return SettingsView{}, ErrSenderRequired
		}
	}
	storedFrom := fromAddress
	if storedFrom == "" {
		storedFrom = current.FromAddress
	}
	updatedBy := userID
	if err := s.store.SaveSettings(ctx, SettingsUpdate{
		Enabled:     params.Enabled,
		APIKeyEnc:   keyEnc,
		FromAddress: storedFrom,
		FromName:    strings.TrimSpace(params.FromName),
		UpdatedBy:   &updatedBy,
	}); err != nil {
		return SettingsView{}, err
	}
	return s.Settings(ctx)
}

type DomainSetupResult struct {
	Settings SettingsView              `json:"settings"`
	DNS      []domains.DNSRecordResult `json:"dns"`
}

// SetupDomain creates or adopts the Resend domain, publishes its records in
// the matching Cloudflare zone and triggers verification. It is idempotent.
func (s *Service) SetupDomain(ctx context.Context, domainName string) (DomainSetupResult, error) {
	settings, client, err := s.client(ctx)
	if err != nil {
		return DomainSetupResult{}, err
	}
	name := strings.ToLower(strings.TrimSpace(domainName))
	if name == "" {
		return DomainSetupResult{}, fmt.Errorf("domain is required")
	}
	dnsDomain, err := s.domains.ResolveDNSDomain(ctx, name)
	if err != nil {
		return DomainSetupResult{}, err
	}

	var domain Domain
	if settings.ResendDomainID != "" && strings.EqualFold(settings.ResendDomainName, name) {
		domain, _ = client.GetDomain(ctx, settings.ResendDomainID)
	}
	if domain.ID == "" {
		domain, err = client.CreateDomain(ctx, name)
		if err != nil {
			// The domain may already exist in this Resend account. Adopt it
			// instead of failing the whole setup.
			listed, listErr := client.ListDomains(ctx)
			if listErr != nil {
				return DomainSetupResult{}, err
			}
			for _, candidate := range listed {
				if strings.EqualFold(candidate.Name, name) {
					domain = candidate
					break
				}
			}
			if domain.ID == "" {
				return DomainSetupResult{}, err
			}
		}
	}

	results, dnsErr := s.domains.UpsertDNSRecords(ctx, dnsDomain.DomainID, dnsSpecs(domain))
	lastError := ""
	if dnsErr != nil {
		lastError = dnsErr.Error()
	}
	if err := s.store.SetDomain(ctx, &dnsDomain.DomainID, domain.ID, domain.Name, domain.Status, domain.Records, lastError); err != nil {
		return DomainSetupResult{}, err
	}
	if dnsErr != nil {
		return DomainSetupResult{}, dnsErr
	}

	if err := client.VerifyDomain(ctx, domain.ID); err != nil {
		lastError = err.Error()
	}
	// Verification is asynchronous; refresh the status once and let the admin
	// verify again later if Resend is still checking DNS.
	if refreshed, err := client.GetDomain(ctx, domain.ID); err == nil {
		domain = refreshed
	}
	if err := s.store.SetDomainStatus(ctx, domain.Status, domain.Records, lastError); err != nil {
		return DomainSetupResult{}, err
	}
	view, err := s.Settings(ctx)
	if err != nil {
		return DomainSetupResult{}, err
	}
	return DomainSetupResult{Settings: view, DNS: results}, nil
}

// RefreshDomain reloads the domain status and records from Resend.
func (s *Service) RefreshDomain(ctx context.Context) (SettingsView, error) {
	settings, client, err := s.client(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	if settings.ResendDomainID == "" {
		return SettingsView{}, ErrDomainRequired
	}
	domain, err := client.GetDomain(ctx, settings.ResendDomainID)
	if err != nil {
		return SettingsView{}, err
	}
	if err := s.store.SetDomainStatus(ctx, domain.Status, domain.Records, ""); err != nil {
		return SettingsView{}, err
	}
	return s.Settings(ctx)
}

// VerifyDomain asks Resend to check the DNS records again and refreshes the
// stored status.
func (s *Service) VerifyDomain(ctx context.Context) (SettingsView, error) {
	settings, client, err := s.client(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	if settings.ResendDomainID == "" {
		return SettingsView{}, ErrDomainRequired
	}
	if err := client.VerifyDomain(ctx, settings.ResendDomainID); err != nil {
		return SettingsView{}, err
	}
	return s.RefreshDomain(ctx)
}

// SendTest sends a test message to one address.
func (s *Service) SendTest(ctx context.Context, to string) error {
	settings, client, err := s.client(ctx)
	if err != nil {
		return err
	}
	if settings.FromAddress == "" {
		return ErrSenderRequired
	}
	if settings.ResendDomainName != "" && !strings.EqualFold(addressDomain(settings.FromAddress), settings.ResendDomainName) {
		return fmt.Errorf("%w: sender must use %s", ErrInvalidAddress, settings.ResendDomainName)
	}
	to = strings.TrimSpace(to)
	if !validAddress(to) {
		return fmt.Errorf("%w: recipient address", ErrInvalidAddress)
	}
	_, err = client.SendEmail(ctx, "", OutgoingEmail{
		From:        sender(settings),
		To:          []string{to},
		Subject:     "TinyCloud test email",
		Text:        "This is a test email from your TinyCloud instance. Email notifications are configured correctly.\n",
		HTML:        testEmail(s.baseURL(ctx), sender(settings)),
		Attachments: []Attachment{logoAttachment()},
	})
	return err
}

func (s *Service) client(ctx context.Context) (Settings, *ResendClient, error) {
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		return Settings{}, nil, err
	}
	if len(settings.APIKeyEnc) == 0 {
		return settings, nil, ErrAPIKeyRequired
	}
	apiKey, err := s.cipher.Decrypt(settings.APIKeyEnc)
	if err != nil {
		return settings, nil, err
	}
	return settings, NewResendClient(s.resendBaseURL, apiKey), nil
}

func (s *Service) notifierLoop(ctx context.Context) {
	leader.RunOnce(ctx, s.store.Pool(), leader.KeyEmailNotifier, s.logger, s.notifyOnce)
	ticker := time.NewTicker(notifyInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			leader.RunOnce(ctx, s.store.Pool(), leader.KeyEmailNotifier, s.logger, s.notifyOnce)
		}
	}
}

// notifyOnce turns failed deployments into outbox rows. The watermark and the
// unique idempotency key make it safe to run repeatedly or after a crash.
func (s *Service) notifyOnce(ctx context.Context) {
	settings, err := s.store.GetSettings(ctx)
	if err != nil {
		s.logger.Warn("email notifier could not load settings", "error", err)
		return
	}
	if !settings.Enabled || len(settings.APIKeyEnc) == 0 || settings.FromAddress == "" {
		return
	}
	failures, err := s.store.FailedDeploymentsSince(ctx, settings.NotifySince, 50)
	if err != nil {
		s.logger.Warn("email notifier could not list failed deployments", "error", err)
		return
	}
	for _, failure := range failures {
		requestedBy := ""
		if failure.RequestedBy != nil {
			requestedBy = *failure.RequestedBy
		}
		recipients, err := s.store.RecipientsForDeployment(ctx, failure.ProjectID, requestedBy)
		if err != nil {
			s.logger.Warn("email notifier could not resolve recipients", "error", err, "deployment_id", failure.ID)
			return
		}
		items := make([]OutboxItem, 0, len(recipients))
		for _, recipient := range recipients {
			items = append(items, s.notification(ctx, failure, recipient))
		}
		if err := s.store.EnqueueEmails(ctx, items); err != nil {
			s.logger.Warn("email notifier could not enqueue", "error", err, "deployment_id", failure.ID)
			return
		}
		if err := s.store.AdvanceNotifySince(ctx, failure.FinishedAt); err != nil {
			s.logger.Warn("email notifier could not advance watermark", "error", err)
			return
		}
	}
}

func (s *Service) notification(ctx context.Context, failure FailedDeployment, recipient string) OutboxItem {
	htmlBody, text := deploymentFailureEmail(failure, s.deploymentURL(ctx, failure))
	deploymentID := failure.ID
	return OutboxItem{
		Kind:           "deployment_failed",
		DeploymentID:   &deploymentID,
		Recipient:      recipient,
		Subject:        "Deployment failed: " + failure.ProjectName,
		BodyText:       text,
		BodyHTML:       htmlBody,
		IdempotencyKey: "deployment_failed:" + failure.ID + ":" + hashRecipient(recipient),
	}
}

// baseURL is the browser address used in email links. An explicit
// TINYCLOUD_PUBLIC_URL wins; otherwise the main domain linked in Domains; the
// CORS origin is only a development fallback.
func (s *Service) baseURL(ctx context.Context) string {
	if s.publicURL != "" {
		return s.publicURL
	}
	if s.mainHostname != nil {
		hostname, err := s.mainHostname(ctx)
		if err != nil {
			s.logger.Warn("email link could not resolve the instance hostname", "error", err)
		} else if hostname != "" {
			return "https://" + hostname
		}
	}
	return s.fallbackURL
}

func (s *Service) deploymentURL(ctx context.Context, failure FailedDeployment) string {
	base := s.baseURL(ctx)
	if base == "" {
		return ""
	}
	return base + "/projects/" + failure.ProjectID + "/deployments"
}

func (s *Service) senderLoop(ctx context.Context) {
	leader.RunOnce(ctx, s.store.Pool(), leader.KeyEmailSender, s.logger, s.sendOnce)
	ticker := time.NewTicker(sendInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			leader.RunOnce(ctx, s.store.Pool(), leader.KeyEmailSender, s.logger, s.sendOnce)
		}
	}
}

func (s *Service) sendOnce(ctx context.Context) {
	settings, client, err := s.client(ctx)
	if err != nil {
		return
	}
	if settings.FromAddress == "" {
		return
	}
	if settings.ResendDomainName != "" && !strings.EqualFold(addressDomain(settings.FromAddress), settings.ResendDomainName) {
		s.logger.Warn("email sender skipped: the sender address does not use the sending domain",
			"from", settings.FromAddress, "domain", settings.ResendDomainName)
		return
	}
	for {
		batch, err := s.store.LeaseEmails(ctx, s.owner, sendLeaseTTL, sendBatch)
		if err != nil {
			s.logger.Warn("email sender could not lease", "error", err)
			return
		}
		for _, item := range batch {
			_, sendErr := client.SendEmail(ctx, item.IdempotencyKey, OutgoingEmail{
				From:        sender(settings),
				To:          []string{item.Recipient},
				Subject:     item.Subject,
				Text:        item.BodyText,
				HTML:        item.BodyHTML,
				Attachments: []Attachment{logoAttachment()},
			})
			if sendErr != nil {
				s.logger.Warn("email send failed", "email_id", item.ID, "error", sendErr)
				if err := s.store.FailEmail(ctx, item.ID, s.owner, sendErr.Error()); err != nil {
					s.logger.Warn("could not record email failure", "email_id", item.ID, "error", err)
				}
				continue
			}
			if err := s.store.CompleteEmail(ctx, item.ID, s.owner); err != nil {
				s.logger.Warn("could not record email success", "email_id", item.ID, "error", err)
			}
		}
		if len(batch) < sendBatch {
			return
		}
	}
}

func sender(settings Settings) string {
	if settings.FromName == "" {
		return settings.FromAddress
	}
	return settings.FromName + " <" + settings.FromAddress + ">"
}

func addressDomain(address string) string {
	at := strings.IndexByte(address, '@')
	if at == -1 {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(address[at+1:]))
}

func validAddress(address string) bool {
	address = strings.TrimSpace(address)
	at := strings.IndexByte(address, '@')
	return at > 0 && at < len(address)-1 &&
		!strings.ContainsAny(address, " \t\r\n") &&
		strings.IndexByte(address[at+1:], '@') == -1
}

// dnsSpecs converts Resend domain records into absolute Cloudflare records.
// Relative names are prefixed with the domain and TXT values lose the quotes
// some Resend responses include.
func dnsSpecs(domain Domain) []domains.DNSRecordSpec {
	specs := make([]domains.DNSRecordSpec, 0, len(domain.Records))
	for _, record := range domain.Records {
		recordType := strings.ToUpper(strings.TrimSpace(record.Type))
		switch recordType {
		case "MX", "TXT", "CNAME":
		default:
			continue
		}
		name := strings.TrimSpace(record.Name)
		if name == "" {
			name = domain.Name
		}
		lowerName := strings.ToLower(name)
		lowerZone := strings.ToLower(domain.Name)
		if lowerName != lowerZone && !strings.HasSuffix(lowerName, "."+lowerZone) {
			name = name + "." + domain.Name
		}
		content := strings.TrimSpace(record.Value)
		if recordType == "TXT" && len(content) >= 2 && strings.HasPrefix(content, `"`) && strings.HasSuffix(content, `"`) {
			content = content[1 : len(content)-1]
		}
		specs = append(specs, domains.DNSRecordSpec{
			Type:     recordType,
			Name:     name,
			Content:  content,
			Priority: record.Priority,
		})
	}
	// DMARC is the missing piece for inbox placement. p=none only asks for
	// reporting and never rejects mail; an existing policy is left untouched.
	specs = append(specs, domains.DNSRecordSpec{
		Type:       "TXT",
		Name:       "_dmarc." + domain.Name,
		Content:    "v=DMARC1; p=none;",
		CreateOnly: true,
	})
	return specs
}

func hashRecipient(address string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(address))))
	return hex.EncodeToString(sum[:8])
}
