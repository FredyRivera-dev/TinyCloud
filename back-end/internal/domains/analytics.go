package domains

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"tinycloud/backend/internal/cloudflare"
)

const (
	analyticsCacheTTL   = 60 * time.Second
	requestsCacheTTL    = 20 * time.Second
	maxAnalyticsDays    = 30
	maxRequestDays      = 30
	maxRequestLimit     = 200
	analyticsQueryLimit = 15 * time.Second
)

var ErrInvalidRequestFilter = errors.New("invalid request filter")

type ProjectAnalyticsTotals struct {
	Requests  int64 `json:"requests"`
	Bytes     int64 `json:"bytes"`
	Visits    int64 `json:"visits"`
	Errors4xx int64 `json:"errors_4xx"`
	Errors5xx int64 `json:"errors_5xx"`
}

type ProjectAnalyticsPoint struct {
	Time     time.Time `json:"time"`
	Requests int64     `json:"requests"`
	Bytes    int64     `json:"bytes"`
	Visits   int64     `json:"visits"`
}

type ProjectAnalyticsBreakdown struct {
	Name     string `json:"name"`
	Requests int64  `json:"requests"`
	Bytes    int64  `json:"bytes"`
	Visits   int64  `json:"visits"`
}

type ProjectAnalyticsStatus struct {
	Status   int   `json:"status"`
	Requests int64 `json:"requests"`
	Bytes    int64 `json:"bytes"`
	Visits   int64 `json:"visits"`
}

type ProjectAnalytics struct {
	Days             int                         `json:"days"`
	GeneratedAt      time.Time                   `json:"generated_at"`
	Totals           ProjectAnalyticsTotals      `json:"totals"`
	Series           []ProjectAnalyticsPoint     `json:"series"`
	Hosts            []ProjectAnalyticsBreakdown `json:"hosts"`
	TopPaths         []ProjectAnalyticsBreakdown `json:"top_paths"`
	Statuses         []ProjectAnalyticsStatus    `json:"statuses"`
	Countries        []ProjectAnalyticsBreakdown `json:"countries"`
	Devices          []ProjectAnalyticsBreakdown `json:"devices"`
	Browsers         []ProjectAnalyticsBreakdown `json:"browsers"`
	OperatingSystems []ProjectAnalyticsBreakdown `json:"operating_systems"`
	Cache            []ProjectAnalyticsBreakdown `json:"cache"`
	Warnings         []string                    `json:"warnings"`
}

type ProjectRequestEntry struct {
	Time        time.Time `json:"time"`
	Host        string    `json:"host"`
	Method      string    `json:"method"`
	Path        string    `json:"path"`
	Query       string    `json:"query"`
	Status      int       `json:"status"`
	IP          string    `json:"ip"`
	Country     string    `json:"country"`
	UserAgent   string    `json:"user_agent"`
	Browser     string    `json:"browser"`
	OS          string    `json:"os"`
	Device      string    `json:"device"`
	CacheStatus string    `json:"cache_status"`
	DurationMS  float64   `json:"duration_ms"`
}

type ProjectRequests struct {
	Days        int                   `json:"days"`
	GeneratedAt time.Time             `json:"generated_at"`
	Requests    []ProjectRequestEntry `json:"requests"`
	Warnings    []string              `json:"warnings"`
	Sampled     bool                  `json:"sampled"`
}

type ProjectRequestParams struct {
	Days   int
	Limit  int
	Host   string
	Method string
	Status string
	Path   string
	Before time.Time
}

type analyticsCacheEntry struct {
	expires   time.Time
	analytics ProjectAnalytics
}

type requestsCacheEntry struct {
	expires  time.Time
	requests ProjectRequests
}

type projectZone struct {
	AccountName string
	ZoneID      string
	DomainName  string
	Hostnames   []string
	Token       string
}

// ProjectAnalytics returns aggregate traffic for every hostname owned by a
// project. Cloudflare is queried per zone and the results are merged and
// cached briefly.
func (s *Service) ProjectAnalytics(ctx context.Context, projectID string, days int) (ProjectAnalytics, error) {
	if days < 1 || days > maxAnalyticsDays {
		return ProjectAnalytics{}, fmt.Errorf("days must be between 1 and %d", maxAnalyticsDays)
	}
	cacheKey := fmt.Sprintf("%s:%d", projectID, days)
	s.analyticsMu.Lock()
	if cached, ok := s.analyticsCache[cacheKey]; ok && time.Now().Before(cached.expires) {
		s.analyticsMu.Unlock()
		return cached.analytics, nil
	}
	s.analyticsMu.Unlock()

	zones, warnings, err := s.projectZones(ctx, projectID)
	if err != nil {
		return ProjectAnalytics{}, err
	}

	now := time.Now().UTC()
	var start time.Time
	if days == 1 {
		start = now.Add(-24 * time.Hour)
	} else {
		start = startOfDayUTC(now).AddDate(0, 0, -(days - 1))
	}

	analytics := ProjectAnalytics{
		Days:             days,
		GeneratedAt:      time.Now().UTC(),
		Series:           analyticsBuckets(now, days),
		Hosts:            make([]ProjectAnalyticsBreakdown, 0),
		TopPaths:         make([]ProjectAnalyticsBreakdown, 0),
		Statuses:         make([]ProjectAnalyticsStatus, 0),
		Countries:        make([]ProjectAnalyticsBreakdown, 0),
		Devices:          make([]ProjectAnalyticsBreakdown, 0),
		Browsers:         make([]ProjectAnalyticsBreakdown, 0),
		OperatingSystems: make([]ProjectAnalyticsBreakdown, 0),
		Cache:            make([]ProjectAnalyticsBreakdown, 0),
		Warnings:         warnings,
	}

	if len(zones) == 0 {
		s.storeAnalytics(cacheKey, analytics)
		return analytics, nil
	}

	type zoneResult struct {
		zone      projectZone
		analytics cloudflare.ZoneAnalytics
		err       error
	}
	results := make(chan zoneResult, len(zones))
	for _, zone := range zones {
		go func(zone projectZone) {
			queryCtx, cancel := context.WithTimeout(ctx, analyticsQueryLimit)
			defer cancel()
			result, err := s.cf.ZoneAnalytics(queryCtx, zone.Token, zone.ZoneID, zone.Hostnames, start, now)
			results <- zoneResult{zone: zone, analytics: result, err: err}
		}(zone)
	}

	seriesIndex := make(map[string]int, len(analytics.Series))
	for i, point := range analytics.Series {
		seriesIndex[analyticsSeriesKey(point.Time, days)] = i
	}
	hostIndex := make(map[string]int)
	pathIndex := make(map[string]int)
	countryIndex := make(map[string]int)
	deviceIndex := make(map[string]int)
	browserIndex := make(map[string]int)
	osIndex := make(map[string]int)
	cacheIndex := make(map[string]int)
	statusIndex := make(map[int]int)
	seenWarnings := make(map[string]bool)
	for _, warning := range warnings {
		seenWarnings[warning] = true
	}
	addWarning := func(message string) {
		if !seenWarnings[message] {
			seenWarnings[message] = true
			analytics.Warnings = append(analytics.Warnings, message)
		}
	}

	for range zones {
		result := <-results
		if result.err != nil {
			if cloudflare.IsAnalyticsUnauthorized(result.err) {
				addWarning(fmt.Sprintf(
					"Cloudflare analytics permission is missing for %s. Add the Analytics Read permission to the API token to see traffic.",
					result.zone.AccountName,
				))
			} else {
				addWarning(fmt.Sprintf("Traffic for %s could not be loaded: %v", result.zone.DomainName, result.err))
			}
			continue
		}

		for _, group := range result.analytics.Hourly {
			analytics.Totals.Requests += group.Requests
			analytics.Totals.Bytes += group.Bytes
			analytics.Totals.Visits += group.Visits

			key := analyticsSeriesKey(group.Hour, days)
			if index, ok := seriesIndex[key]; ok {
				analytics.Series[index].Requests += group.Requests
				analytics.Series[index].Bytes += group.Bytes
				analytics.Series[index].Visits += group.Visits
			}
			addBreakdown(hostIndex, &analytics.Hosts, group.Hostname, group.Requests, group.Bytes, group.Visits)
		}
		for _, item := range result.analytics.Paths {
			addBreakdown(pathIndex, &analytics.TopPaths, item.Name, item.Requests, item.Bytes, item.Visits)
		}
		for _, item := range result.analytics.Countries {
			addBreakdown(countryIndex, &analytics.Countries, item.Name, item.Requests, item.Bytes, item.Visits)
		}
		for _, item := range result.analytics.Devices {
			addBreakdown(deviceIndex, &analytics.Devices, item.Name, item.Requests, item.Bytes, item.Visits)
		}
		for _, item := range result.analytics.Browsers {
			addBreakdown(browserIndex, &analytics.Browsers, item.Name, item.Requests, item.Bytes, item.Visits)
		}
		for _, item := range result.analytics.OperatingSystems {
			addBreakdown(osIndex, &analytics.OperatingSystems, item.Name, item.Requests, item.Bytes, item.Visits)
		}
		for _, item := range result.analytics.Cache {
			addBreakdown(cacheIndex, &analytics.Cache, item.Name, item.Requests, item.Bytes, item.Visits)
		}
		for _, item := range result.analytics.Statuses {
			index, ok := statusIndex[item.Status]
			if !ok {
				statusIndex[item.Status] = len(analytics.Statuses)
				analytics.Statuses = append(analytics.Statuses, ProjectAnalyticsStatus{Status: item.Status})
				index = statusIndex[item.Status]
			}
			analytics.Statuses[index].Requests += item.Requests
			analytics.Statuses[index].Bytes += item.Bytes
			analytics.Statuses[index].Visits += item.Visits
		}
	}

	for _, item := range analytics.Statuses {
		switch {
		case item.Status >= 400 && item.Status < 500:
			analytics.Totals.Errors4xx += item.Requests
		case item.Status >= 500 && item.Status < 600:
			analytics.Totals.Errors5xx += item.Requests
		}
	}

	sortBreakdowns(analytics.Hosts)
	sortBreakdowns(analytics.TopPaths)
	sortBreakdowns(analytics.Countries)
	sortBreakdowns(analytics.Devices)
	sortBreakdowns(analytics.Browsers)
	sortBreakdowns(analytics.OperatingSystems)
	sortBreakdowns(analytics.Cache)
	sort.Slice(analytics.Statuses, func(i, j int) bool {
		if analytics.Statuses[i].Requests != analytics.Statuses[j].Requests {
			return analytics.Statuses[i].Requests > analytics.Statuses[j].Requests
		}
		return analytics.Statuses[i].Status < analytics.Statuses[j].Status
	})
	analytics.TopPaths = limitBreakdowns(analytics.TopPaths, 10)
	analytics.Countries = limitBreakdowns(analytics.Countries, 10)
	analytics.Devices = limitBreakdowns(analytics.Devices, 6)
	analytics.Browsers = limitBreakdowns(analytics.Browsers, 6)
	analytics.OperatingSystems = limitBreakdowns(analytics.OperatingSystems, 6)
	analytics.Cache = limitBreakdowns(analytics.Cache, 6)

	s.storeAnalytics(cacheKey, analytics)
	return analytics, nil
}

// ProjectRequests returns recent sampled requests for a project. Filters are
// applied by Cloudflare and the hostnames are always resolved from the project
// routes, so a user cannot query another project's traffic.
func (s *Service) ProjectRequests(ctx context.Context, projectID string, params ProjectRequestParams) (ProjectRequests, error) {
	if params.Days < 1 || params.Days > maxRequestDays {
		return ProjectRequests{}, fmt.Errorf("%w: days must be between 1 and %d", ErrInvalidRequestFilter, maxRequestDays)
	}
	if params.Limit < 1 || params.Limit > maxRequestLimit {
		return ProjectRequests{}, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidRequestFilter, maxRequestLimit)
	}
	params.Host = strings.ToLower(strings.TrimSpace(params.Host))
	params.Method = strings.ToUpper(strings.TrimSpace(params.Method))
	params.Status = strings.ToLower(strings.TrimSpace(params.Status))
	params.Path = strings.TrimSpace(params.Path)
	if len(params.Path) > 200 {
		params.Path = params.Path[:200]
	}
	if params.Method != "" && !validHTTPMethod(params.Method) {
		return ProjectRequests{}, fmt.Errorf("%w: invalid method", ErrInvalidRequestFilter)
	}
	if params.Status != "" && !validStatusFilter(params.Status) {
		return ProjectRequests{}, fmt.Errorf("%w: status must be a code or a class like 4xx", ErrInvalidRequestFilter)
	}

	cacheKey := requestsCacheKey(projectID, params)
	s.requestsMu.Lock()
	if cached, ok := s.requestsCache[cacheKey]; ok && time.Now().Before(cached.expires) {
		s.requestsMu.Unlock()
		return cached.requests, nil
	}
	s.requestsMu.Unlock()

	zones, warnings, err := s.projectZones(ctx, projectID)
	if err != nil {
		return ProjectRequests{}, err
	}
	if params.Host != "" {
		filtered := zones[:0]
		for _, zone := range zones {
			hostnames := make([]string, 0, len(zone.Hostnames))
			for _, hostname := range zone.Hostnames {
				if hostname == params.Host {
					hostnames = append(hostnames, hostname)
				}
			}
			if len(hostnames) == 0 {
				continue
			}
			zone.Hostnames = hostnames
			filtered = append(filtered, zone)
		}
		zones = filtered
		if len(zones) == 0 {
			return ProjectRequests{}, fmt.Errorf("%w: host is not linked to this project", ErrInvalidRequestFilter)
		}
	}

	now := time.Now().UTC()
	end := now
	if !params.Before.IsZero() {
		end = params.Before.UTC()
	}
	start := end.Add(-time.Duration(params.Days) * 24 * time.Hour)

	result := ProjectRequests{
		Days:        params.Days,
		GeneratedAt: time.Now().UTC(),
		Requests:    make([]ProjectRequestEntry, 0),
		Warnings:    warnings,
		Sampled:     true,
	}
	if len(zones) == 0 {
		s.storeRequests(cacheKey, result)
		return result, nil
	}

	type zoneResult struct {
		zone     projectZone
		requests []cloudflare.RequestEntry
		err      error
	}
	results := make(chan zoneResult, len(zones))
	for _, zone := range zones {
		go func(zone projectZone) {
			queryCtx, cancel := context.WithTimeout(ctx, analyticsQueryLimit)
			defer cancel()
			requests, err := s.cf.ZoneRequests(queryCtx, zone.Token, zone.ZoneID, zone.Hostnames, start, end, cloudflare.RequestFilter{
				Host:   params.Host,
				Method: params.Method,
				Status: params.Status,
				Path:   params.Path,
				Before: end,
				Limit:  params.Limit,
			})
			results <- zoneResult{zone: zone, requests: requests, err: err}
		}(zone)
	}

	seenWarnings := make(map[string]bool, len(warnings))
	for _, warning := range warnings {
		seenWarnings[warning] = true
	}
	addWarning := func(message string) {
		if !seenWarnings[message] {
			seenWarnings[message] = true
			result.Warnings = append(result.Warnings, message)
		}
	}
	for range zones {
		zoneResult := <-results
		if zoneResult.err != nil {
			if cloudflare.IsAnalyticsUnauthorized(zoneResult.err) {
				addWarning(fmt.Sprintf(
					"Cloudflare analytics permission is missing for %s. Add the Analytics Read permission to the API token to see requests.",
					zoneResult.zone.AccountName,
				))
			} else {
				addWarning(fmt.Sprintf("Requests for %s could not be loaded: %v", zoneResult.zone.DomainName, zoneResult.err))
			}
			continue
		}
		for _, entry := range zoneResult.requests {
			result.Requests = append(result.Requests, ProjectRequestEntry{
				Time:        entry.Datetime,
				Host:        entry.Host,
				Method:      entry.Method,
				Path:        entry.Path,
				Query:       entry.Query,
				Status:      entry.Status,
				IP:          entry.IP,
				Country:     entry.Country,
				UserAgent:   entry.UserAgent,
				Browser:     entry.Browser,
				OS:          entry.OS,
				Device:      entry.Device,
				CacheStatus: entry.CacheStatus,
				DurationMS:  entry.DurationMS,
			})
		}
	}

	sort.Slice(result.Requests, func(i, j int) bool {
		return result.Requests[i].Time.After(result.Requests[j].Time)
	})
	if len(result.Requests) > params.Limit {
		result.Requests = result.Requests[:params.Limit]
	}
	s.storeRequests(cacheKey, result)
	return result, nil
}

func (s *Service) projectZones(ctx context.Context, projectID string) ([]projectZone, []string, error) {
	accounts, err := s.store.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	zones := make([]projectZone, 0)
	warnings := make([]string, 0)
	seenWarnings := make(map[string]bool)
	for _, account := range accounts {
		hostnamesByDomain := make(map[string][]string)
		domainNames := make(map[string]string)
		for _, domain := range account.Domains {
			seenHostnames := make(map[string]bool)
			for _, route := range domain.Routes {
				if route.ProjectID != projectID || route.State == "removing" {
					continue
				}
				hostname := strings.ToLower(strings.TrimSpace(route.Hostname))
				if hostname == "" || seenHostnames[hostname] {
					continue
				}
				seenHostnames[hostname] = true
				hostnamesByDomain[domain.ZoneID] = append(hostnamesByDomain[domain.ZoneID], hostname)
			}
			if len(hostnamesByDomain[domain.ZoneID]) > 0 {
				domainNames[domain.ZoneID] = domain.Name
			}
		}
		if len(hostnamesByDomain) == 0 {
			continue
		}
		token, err := s.decrypt(account.APITokenEnc)
		if err != nil {
			message := fmt.Sprintf("Traffic for %s is unavailable: the stored API token could not be decrypted.", account.Name)
			if !seenWarnings[message] {
				seenWarnings[message] = true
				warnings = append(warnings, message)
			}
			continue
		}
		for zoneID, hostnames := range hostnamesByDomain {
			sort.Strings(hostnames)
			zones = append(zones, projectZone{
				AccountName: account.Name,
				ZoneID:      zoneID,
				DomainName:  domainNames[zoneID],
				Hostnames:   hostnames,
				Token:       token,
			})
		}
	}
	sort.Slice(zones, func(i, j int) bool {
		if zones[i].DomainName != zones[j].DomainName {
			return zones[i].DomainName < zones[j].DomainName
		}
		return zones[i].ZoneID < zones[j].ZoneID
	})
	return zones, warnings, nil
}

func analyticsBuckets(now time.Time, days int) []ProjectAnalyticsPoint {
	if days == 1 {
		end := now.Truncate(time.Hour)
		start := end.Add(-23 * time.Hour)
		points := make([]ProjectAnalyticsPoint, 0, 24)
		for i := 0; i < 24; i++ {
			points = append(points, ProjectAnalyticsPoint{Time: start.Add(time.Duration(i) * time.Hour)})
		}
		return points
	}
	start := startOfDayUTC(now)
	points := make([]ProjectAnalyticsPoint, 0, days)
	for i := 0; i < days; i++ {
		points = append(points, ProjectAnalyticsPoint{Time: start.AddDate(0, 0, i-(days-1))})
	}
	return points
}

func analyticsSeriesKey(value time.Time, days int) string {
	value = value.UTC()
	if days == 1 {
		return value.Truncate(time.Hour).Format(time.RFC3339)
	}
	return value.Format("2006-01-02")
}

func addBreakdown(index map[string]int, target *[]ProjectAnalyticsBreakdown, name string, requests, bytes, visits int64) {
	if name == "" {
		name = "Unknown"
	}
	position, ok := index[name]
	if !ok {
		index[name] = len(*target)
		*target = append(*target, ProjectAnalyticsBreakdown{Name: name})
		position = index[name]
	}
	item := &(*target)[position]
	item.Requests += requests
	item.Bytes += bytes
	item.Visits += visits
}

func sortBreakdowns(items []ProjectAnalyticsBreakdown) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Requests != items[j].Requests {
			return items[i].Requests > items[j].Requests
		}
		return items[i].Name < items[j].Name
	})
}

func limitBreakdowns(items []ProjectAnalyticsBreakdown, limit int) []ProjectAnalyticsBreakdown {
	if len(items) <= limit {
		return items
	}
	return items[:limit]
}

func requestsCacheKey(projectID string, params ProjectRequestParams) string {
	return fmt.Sprintf("%s|%d|%d|%s|%s|%s|%s|%s",
		projectID, params.Days, params.Limit, params.Host, params.Method,
		params.Status, params.Path, params.Before.UTC().Format(time.RFC3339Nano),
	)
}

func (s *Service) storeAnalytics(key string, analytics ProjectAnalytics) {
	s.analyticsMu.Lock()
	s.analyticsCache[key] = analyticsCacheEntry{
		expires:   time.Now().Add(analyticsCacheTTL),
		analytics: analytics,
	}
	s.analyticsMu.Unlock()
}

func (s *Service) storeRequests(key string, requests ProjectRequests) {
	s.requestsMu.Lock()
	s.requestsCache[key] = requestsCacheEntry{
		expires:  time.Now().Add(requestsCacheTTL),
		requests: requests,
	}
	s.requestsMu.Unlock()
}

func validHTTPMethod(method string) bool {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE":
		return true
	default:
		return false
	}
}

func validStatusFilter(status string) bool {
	if len(status) == 3 && status[0] >= '1' && status[0] <= '5' && status[1:] == "xx" {
		return true
	}
	if len(status) == 3 {
		for _, char := range status {
			if char < '0' || char > '9' {
				return false
			}
		}
		code := int(status[0]-'0')*100 + int(status[1]-'0')*10 + int(status[2]-'0')
		return code >= 100 && code <= 599
	}
	return false
}
