package domains

import (
	"context"
	"fmt"
	"strings"

	"tinycloud/backend/internal/cloudflare"
)

// DNSRecordSpec is one record to publish for an external service such as
// Resend. Name is an absolute hostname inside a linked zone.
type DNSRecordSpec struct {
	Type     string
	Name     string
	Content  string
	TTL      int
	Priority int
	// CreateOnly keeps an existing record untouched instead of updating it.
	CreateOnly bool
}

type DNSRecordResult struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Action   string `json:"action"`
	RecordID string `json:"record_id"`
}

type DNSDomain struct {
	DomainID  string
	AccountID string
	ZoneID    string
	Name      string
}

// ResolveDNSDomain returns the linked Cloudflare zone that owns hostname.
func (s *Service) ResolveDNSDomain(ctx context.Context, hostname string) (DNSDomain, error) {
	accounts, err := s.store.List(ctx)
	if err != nil {
		return DNSDomain{}, err
	}
	account, domain, ok := findDomainForHostname(accounts, hostname)
	if !ok {
		return DNSDomain{}, fmt.Errorf("%w: %s", ErrDomainNotLinked, hostname)
	}
	return DNSDomain{DomainID: domain.ID, AccountID: account.ID, ZoneID: domain.ZoneID, Name: domain.Name}, nil
}

// UpsertDNSRecords creates or updates DNS records in a linked zone with the
// stored Cloudflare token. It is idempotent: unchanged records are left alone,
// so a failed setup can be retried safely. The token never leaves this
// package.
func (s *Service) UpsertDNSRecords(ctx context.Context, domainID string, specs []DNSRecordSpec) ([]DNSRecordResult, error) {
	if len(specs) == 0 {
		return []DNSRecordResult{}, nil
	}
	domain, err := s.store.DomainByID(ctx, domainID)
	if err != nil {
		return nil, err
	}
	unlock := s.accountLocks.Lock(domain.AccountID)
	defer unlock()

	account, err := s.store.AccountByID(ctx, domain.AccountID)
	if err != nil {
		return nil, err
	}
	token, err := s.decrypt(account.APITokenEnc)
	if err != nil {
		return nil, err
	}

	results := make([]DNSRecordResult, 0, len(specs))
	for _, spec := range specs {
		recordType := strings.ToUpper(strings.TrimSpace(spec.Type))
		switch recordType {
		case "MX", "TXT", "CNAME":
		default:
			return nil, fmt.Errorf("unsupported DNS record type %q", spec.Type)
		}
		name := strings.TrimSuffix(strings.TrimSpace(spec.Name), ".")
		lowerName := strings.ToLower(name)
		lowerZone := strings.ToLower(domain.Name)
		if name == "" || (lowerName != lowerZone && !strings.HasSuffix(lowerName, "."+lowerZone)) {
			return nil, fmt.Errorf("%w: %s is not inside %s", ErrDomainNotLinked, spec.Name, domain.Name)
		}
		// Cloudflare splits TXT values longer than 255 bytes into DNS
		// character strings itself, so long DKIM values are sent whole.
		content := strings.TrimSpace(spec.Content)
		if content == "" {
			return nil, fmt.Errorf("DNS record %s %s has no content", recordType, name)
		}

		input := cloudflare.DNSRecordInput{
			Type:    recordType,
			Name:    name,
			Content: content,
			TTL:     spec.TTL,
			// Verification records must never be proxied.
			Proxied: false,
		}
		if input.TTL <= 0 {
			input.TTL = 1 // Cloudflare automatic TTL
		}
		if recordType == "MX" {
			priority := spec.Priority
			if priority <= 0 {
				priority = 10
			}
			input.Priority = &priority
		}

		existing, err := s.cf.ListDNSRecords(ctx, token, domain.ZoneID, name, recordType)
		if err != nil {
			return nil, err
		}
		if len(existing) > 0 {
			current := existing[0]
			sameContent := strings.TrimSpace(current.Content) == content
			samePriority := input.Priority == nil || current.Priority == *input.Priority
			if sameContent && samePriority {
				results = append(results, DNSRecordResult{Name: name, Type: recordType, Action: "unchanged", RecordID: current.ID})
				continue
			}
			if spec.CreateOnly {
				// An operator-managed record (for example a stricter DMARC
				// policy) wins over the default.
				results = append(results, DNSRecordResult{Name: name, Type: recordType, Action: "kept", RecordID: current.ID})
				continue
			}
			updated, err := s.cf.UpdateDNSRecord(ctx, token, domain.ZoneID, current.ID, input)
			if err != nil {
				return nil, err
			}
			results = append(results, DNSRecordResult{Name: name, Type: recordType, Action: "updated", RecordID: updated.ID})
			continue
		}
		created, err := s.cf.CreateDNSRecord(ctx, token, domain.ZoneID, input)
		if err != nil {
			return nil, err
		}
		results = append(results, DNSRecordResult{Name: name, Type: recordType, Action: "created", RecordID: created.ID})
	}
	return results, nil
}
