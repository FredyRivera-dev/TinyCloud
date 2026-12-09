package cloudflare

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// AnalyticsBreakdown is one aggregated dimension value, such as a path,
// country, browser or hostname.
type AnalyticsBreakdown struct {
	Name     string
	Requests int64
	Bytes    int64
	Visits   int64
}

// AnalyticsStatusBreakdown is one aggregated HTTP status code.
type AnalyticsStatusBreakdown struct {
	Status   int
	Requests int64
	Bytes    int64
	Visits   int64
}

// ZoneAnalytics is the aggregate traffic for one zone and a set of hostnames.
type ZoneAnalytics struct {
	Hourly           []UsageGroup
	Paths            []AnalyticsBreakdown
	Statuses         []AnalyticsStatusBreakdown
	Countries        []AnalyticsBreakdown
	Devices          []AnalyticsBreakdown
	Browsers         []AnalyticsBreakdown
	OperatingSystems []AnalyticsBreakdown
	Cache            []AnalyticsBreakdown
}

// RequestEntry is one sampled HTTP request from Cloudflare's adaptive dataset.
type RequestEntry struct {
	Datetime    time.Time
	Host        string
	Method      string
	Path        string
	Query       string
	Status      int
	IP          string
	Country     string
	UserAgent   string
	Browser     string
	OS          string
	Device      string
	CacheStatus string
	DurationMS  float64
}

// RequestFilter narrows a request log query. Hostnames are validated by the
// caller, which owns the project route mapping.
type RequestFilter struct {
	Host   string
	Method string
	Status string
	Path   string
	Before time.Time
	Limit  int
}

type graphQLError struct {
	Message string `json:"message"`
	Path    []any  `json:"path,omitempty"`
}

type analyticsGroupResponse struct {
	Count int64 `json:"count"`
	Sum   struct {
		Visits            int64 `json:"visits"`
		EdgeResponseBytes int64 `json:"edgeResponseBytes"`
	} `json:"sum"`
	Dimensions struct {
		DatetimeHour          string `json:"datetimeHour"`
		Date                  string `json:"date"`
		ClientRequestHTTPHost string `json:"clientRequestHTTPHost"`
		ClientRequestPath     string `json:"clientRequestPath"`
		ClientCountryName     string `json:"clientCountryName"`
		ClientDeviceType      string `json:"clientDeviceType"`
		UserAgentBrowser      string `json:"userAgentBrowser"`
		UserAgentOS           string `json:"userAgentOS"`
		CacheStatus           string `json:"cacheStatus"`
	} `json:"dimensions"`
}

type analyticsStatusResponse struct {
	Count int64 `json:"count"`
	Sum   struct {
		Visits            int64 `json:"visits"`
		EdgeResponseBytes int64 `json:"edgeResponseBytes"`
	} `json:"sum"`
	Dimensions struct {
		EdgeResponseStatus int `json:"edgeResponseStatus"`
	} `json:"dimensions"`
}

type zoneAnalyticsResponse struct {
	Data struct {
		Viewer struct {
			Zones []struct {
				Hourly           []analyticsGroupResponse  `json:"hourly"`
				Paths            []analyticsGroupResponse  `json:"paths"`
				Statuses         []analyticsStatusResponse `json:"statuses"`
				Countries        []analyticsGroupResponse  `json:"countries"`
				Devices          []analyticsGroupResponse  `json:"devices"`
				Browsers         []analyticsGroupResponse  `json:"browsers"`
				OperatingSystems []analyticsGroupResponse  `json:"operatingSystems"`
				Cache            []analyticsGroupResponse  `json:"cache"`
			} `json:"zones"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []graphQLError `json:"errors"`
}

type zoneRequestsResponse struct {
	Data struct {
		Viewer struct {
			Zones []struct {
				Requests []struct {
					Datetime                 string  `json:"datetime"`
					ClientRequestHTTPHost    string  `json:"clientRequestHTTPHost"`
					ClientRequestHTTPMethod  string  `json:"clientRequestHTTPMethodName"`
					ClientRequestPath        string  `json:"clientRequestPath"`
					ClientRequestQuery       string  `json:"clientRequestQuery"`
					EdgeResponseStatus       int     `json:"edgeResponseStatus"`
					ClientIP                 string  `json:"clientIP"`
					ClientCountryName        string  `json:"clientCountryName"`
					UserAgent                string  `json:"userAgent"`
					UserAgentBrowser         string  `json:"userAgentBrowser"`
					UserAgentOS              string  `json:"userAgentOS"`
					ClientDeviceType         string  `json:"clientDeviceType"`
					CacheStatus              string  `json:"cacheStatus"`
					OriginResponseDurationMS float64 `json:"originResponseDurationMs"`
				} `json:"requests"`
			} `json:"zones"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []graphQLError `json:"errors"`
}

const analyticsGroupLimit = 10000

func hostnameFilter(hostnames []string) string {
	parts := make([]string, 0, len(hostnames))
	seen := make(map[string]bool, len(hostnames))
	for _, hostname := range hostnames {
		hostname = strings.ToLower(strings.TrimSpace(hostname))
		if hostname == "" || seen[hostname] {
			continue
		}
		seen[hostname] = true
		parts = append(parts, "{clientRequestHTTPHost: "+strconv.Quote(hostname)+"}")
	}
	return strings.Join(parts, ", ")
}

func (c *Client) graphQLPost(ctx context.Context, token, query string, variables map[string]any) ([]byte, error) {
	payload, err := json.Marshal(graphQLRequest{Query: query, Variables: variables})
	if err != nil {
		return nil, fmt.Errorf("encode cloudflare analytics query: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/graphql", bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("create cloudflare analytics request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)

	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cloudflare analytics request failed: %w", err)
	}
	defer res.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(res.Body, maxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("read cloudflare analytics response: %w", err)
	}

	var envelope struct {
		Errors []graphQLError `json:"errors"`
	}
	jsonErr := json.Unmarshal(raw, &envelope)
	if jsonErr != nil {
		return nil, &APIError{
			Status:  res.StatusCode,
			Message: "Cloudflare analytics returned a non-JSON response",
			Method:  http.MethodPost,
			Path:    "/graphql",
		}
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		message := "Cloudflare analytics request failed"
		if len(envelope.Errors) > 0 && envelope.Errors[0].Message != "" {
			message = graphQLErrorMessage(envelope.Errors)
		}
		return nil, graphQLStatusError(res.StatusCode, message)
	}
	if len(envelope.Errors) > 0 {
		return nil, graphQLMessageError(graphQLErrorMessage(envelope.Errors))
	}
	return raw, nil
}

func graphQLErrorMessage(errors []graphQLError) string {
	messages := make([]string, 0, len(errors))
	for _, item := range errors {
		if item.Message != "" {
			messages = append(messages, item.Message)
		}
	}
	if len(messages) == 0 {
		return "Cloudflare analytics request failed"
	}
	return strings.Join(messages, "; ")
}

func graphQLStatusError(status int, message string) error {
	lower := strings.ToLower(message)
	if status == http.StatusUnauthorized ||
		status == http.StatusForbidden ||
		strings.Contains(lower, "not authorized") ||
		strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "permission") ||
		strings.Contains(lower, "authentication") {
		return fmt.Errorf("%w: %s", ErrAnalyticsUnauthorized, redactToken(message))
	}
	return &APIError{
		Status:  status,
		Message: redactToken(message),
		Method:  http.MethodPost,
		Path:    "/graphql",
	}
}

func graphQLMessageError(message string) error {
	lower := strings.ToLower(message)
	if strings.Contains(lower, "not authorized") ||
		strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "permission") ||
		strings.Contains(lower, "authentication") {
		return fmt.Errorf("%w: %s", ErrAnalyticsUnauthorized, redactToken(message))
	}
	return fmt.Errorf("cloudflare analytics: %s", redactToken(message))
}

// ZoneAnalytics returns hourly totals and dimension breakdowns for the given
// hostnames in one zone. Cloudflare's adaptive dataset is sampled, so values
// are estimates.
func (c *Client) ZoneAnalytics(ctx context.Context, token, zoneID string, hostnames []string, start, end time.Time) (ZoneAnalytics, error) {
	orFilter := hostnameFilter(hostnames)
	if orFilter == "" {
		return ZoneAnalytics{}, nil
	}
	daily := end.Sub(start) > 48*time.Hour
	timeDimension := "datetimeHour"
	timeOrder := "datetimeHour_ASC"
	if daily {
		timeDimension = "date"
		timeOrder = "date_ASC"
	}
	filter := fmt.Sprintf(`datetime_geq: $start, datetime_lt: $end, requestSource: "eyeball", OR: [%s]`, orFilter)
	query := fmt.Sprintf(`query TinyCloudProjectAnalytics($zoneTag: string, $start: Time, $end: Time) {
  viewer {
    zones(filter: {zoneTag: $zoneTag}) {
      hourly: httpRequestsAdaptiveGroups(
        limit: %d
        filter: {%s}
        orderBy: [%s]
      ) {
        count
        sum { visits edgeResponseBytes }
        dimensions { %s clientRequestHTTPHost }
      }
      paths: httpRequestsAdaptiveGroups(
        limit: 20
        filter: {%s}
        orderBy: [count_DESC]
      ) {
        count
        sum { visits edgeResponseBytes }
        dimensions { clientRequestPath }
      }
      statuses: httpRequestsAdaptiveGroups(
        limit: 100
        filter: {%s}
        orderBy: [count_DESC]
      ) {
        count
        sum { visits edgeResponseBytes }
        dimensions { edgeResponseStatus }
      }
      countries: httpRequestsAdaptiveGroups(
        limit: 20
        filter: {%s}
        orderBy: [count_DESC]
      ) {
        count
        sum { visits edgeResponseBytes }
        dimensions { clientCountryName }
      }
      devices: httpRequestsAdaptiveGroups(
        limit: 10
        filter: {%s}
        orderBy: [count_DESC]
      ) {
        count
        sum { visits edgeResponseBytes }
        dimensions { clientDeviceType }
      }
      browsers: httpRequestsAdaptiveGroups(
        limit: 20
        filter: {%s}
        orderBy: [count_DESC]
      ) {
        count
        sum { visits edgeResponseBytes }
        dimensions { userAgentBrowser }
      }
      operatingSystems: httpRequestsAdaptiveGroups(
        limit: 20
        filter: {%s}
        orderBy: [count_DESC]
      ) {
        count
        sum { visits edgeResponseBytes }
        dimensions { userAgentOS }
      }
      cache: httpRequestsAdaptiveGroups(
        limit: 10
        filter: {%s}
        orderBy: [count_DESC]
      ) {
        count
        sum { visits edgeResponseBytes }
        dimensions { cacheStatus }
      }
    }
  }
}`, analyticsGroupLimit, filter, timeOrder, timeDimension, filter, filter, filter, filter, filter, filter, filter)

	raw, err := c.graphQLPost(ctx, token, query, map[string]any{
		"zoneTag": zoneID,
		"start":   start.UTC().Format(time.RFC3339),
		"end":     end.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return ZoneAnalytics{}, err
	}

	var response zoneAnalyticsResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return ZoneAnalytics{}, fmt.Errorf("decode cloudflare analytics response: %w", err)
	}
	if len(response.Data.Viewer.Zones) == 0 {
		return ZoneAnalytics{}, nil
	}
	zone := response.Data.Viewer.Zones[0]

	out := ZoneAnalytics{
		Hourly:           make([]UsageGroup, 0, len(zone.Hourly)),
		Paths:            make([]AnalyticsBreakdown, 0, len(zone.Paths)),
		Statuses:         make([]AnalyticsStatusBreakdown, 0, len(zone.Statuses)),
		Countries:        make([]AnalyticsBreakdown, 0, len(zone.Countries)),
		Devices:          make([]AnalyticsBreakdown, 0, len(zone.Devices)),
		Browsers:         make([]AnalyticsBreakdown, 0, len(zone.Browsers)),
		OperatingSystems: make([]AnalyticsBreakdown, 0, len(zone.OperatingSystems)),
		Cache:            make([]AnalyticsBreakdown, 0, len(zone.Cache)),
	}
	for _, item := range zone.Hourly {
		var hour time.Time
		if daily {
			parsed, err := time.Parse("2006-01-02", item.Dimensions.Date)
			if err != nil {
				parsed, err = time.Parse(time.RFC3339Nano, item.Dimensions.Date)
			}
			if err != nil {
				continue
			}
			hour = parsed.UTC()
		} else {
			parsed, err := time.Parse(time.RFC3339Nano, item.Dimensions.DatetimeHour)
			if err != nil {
				continue
			}
			hour = parsed
		}
		hostname := strings.ToLower(item.Dimensions.ClientRequestHTTPHost)
		if hostname == "" {
			continue
		}
		out.Hourly = append(out.Hourly, UsageGroup{
			Hostname: hostname,
			Hour:     hour,
			Requests: item.Count,
			Bytes:    item.Sum.EdgeResponseBytes,
			Visits:   item.Sum.Visits,
		})
	}
	for _, item := range zone.Paths {
		out.Paths = append(out.Paths, AnalyticsBreakdown{
			Name:     emptyFallback(item.Dimensions.ClientRequestPath, "/"),
			Requests: item.Count,
			Bytes:    item.Sum.EdgeResponseBytes,
			Visits:   item.Sum.Visits,
		})
	}
	for _, item := range zone.Statuses {
		if item.Dimensions.EdgeResponseStatus <= 0 {
			continue
		}
		out.Statuses = append(out.Statuses, AnalyticsStatusBreakdown{
			Status:   item.Dimensions.EdgeResponseStatus,
			Requests: item.Count,
			Bytes:    item.Sum.EdgeResponseBytes,
			Visits:   item.Sum.Visits,
		})
	}
	for _, item := range zone.Countries {
		out.Countries = append(out.Countries, AnalyticsBreakdown{
			Name:     emptyFallback(item.Dimensions.ClientCountryName, "Unknown"),
			Requests: item.Count,
			Bytes:    item.Sum.EdgeResponseBytes,
			Visits:   item.Sum.Visits,
		})
	}
	for _, item := range zone.Devices {
		out.Devices = append(out.Devices, AnalyticsBreakdown{
			Name:     emptyFallback(item.Dimensions.ClientDeviceType, "Unknown"),
			Requests: item.Count,
			Bytes:    item.Sum.EdgeResponseBytes,
			Visits:   item.Sum.Visits,
		})
	}
	for _, item := range zone.Browsers {
		out.Browsers = append(out.Browsers, AnalyticsBreakdown{
			Name:     emptyFallback(item.Dimensions.UserAgentBrowser, "Unknown"),
			Requests: item.Count,
			Bytes:    item.Sum.EdgeResponseBytes,
			Visits:   item.Sum.Visits,
		})
	}
	for _, item := range zone.OperatingSystems {
		out.OperatingSystems = append(out.OperatingSystems, AnalyticsBreakdown{
			Name:     emptyFallback(item.Dimensions.UserAgentOS, "Unknown"),
			Requests: item.Count,
			Bytes:    item.Sum.EdgeResponseBytes,
			Visits:   item.Sum.Visits,
		})
	}
	for _, item := range zone.Cache {
		out.Cache = append(out.Cache, AnalyticsBreakdown{
			Name:     emptyFallback(item.Dimensions.CacheStatus, "unknown"),
			Requests: item.Count,
			Bytes:    item.Sum.EdgeResponseBytes,
			Visits:   item.Sum.Visits,
		})
	}
	return out, nil
}

func shouldRetryRequestQuery(err error) bool {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if IsAnalyticsUnauthorized(err) {
		return false
	}
	// Cloudflare returns HTTP 400 with a GraphQL validation message when the
	// plan does not expose an optional field. Retry with the reduced query.
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "field") ||
		strings.Contains(message, "does not have access") ||
		strings.Contains(message, "not available") ||
		strings.Contains(message, "unknown") ||
		strings.Contains(message, "cannot query")
}

func emptyFallback(value, fallback string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return fallback
	}
	return value
}

// ZoneRequests returns recent sampled requests for the given hostnames in one
// zone. Cloudflare's raw adaptive dataset may not expose the timing field on
// every plan, so the query retries without it.
func (c *Client) ZoneRequests(ctx context.Context, token, zoneID string, hostnames []string, start, end time.Time, filter RequestFilter) ([]RequestEntry, error) {
	hostFilter := ""
	if filter.Host != "" {
		hostFilter = "clientRequestHTTPHost: " + strconv.Quote(strings.ToLower(strings.TrimSpace(filter.Host)))
	} else {
		orFilter := hostnameFilter(hostnames)
		if orFilter == "" {
			return nil, nil
		}
		hostFilter = "OR: [" + orFilter + "]"
	}
	if filter.Before.IsZero() {
		filter.Before = end
	}
	parts := []string{
		"datetime_geq: $start",
		"datetime_lt: $before",
		`requestSource: "eyeball"`,
		hostFilter,
	}
	if method := strings.ToUpper(strings.TrimSpace(filter.Method)); method != "" {
		parts = append(parts, "clientRequestHTTPMethodName: "+strconv.Quote(method))
	}
	if status := strings.ToLower(strings.TrimSpace(filter.Status)); status != "" {
		switch {
		case len(status) == 3 && strings.HasSuffix(status, "xx"):
			base := int(status[0]-'0') * 100
			parts = append(parts,
				fmt.Sprintf("edgeResponseStatus_geq: %d", base),
				fmt.Sprintf("edgeResponseStatus_lt: %d", base+100),
			)
		default:
			if code, err := strconv.Atoi(status); err == nil && code >= 100 && code <= 599 {
				parts = append(parts, fmt.Sprintf("edgeResponseStatus: %d", code))
			}
		}
	}
	if path := strings.TrimSpace(filter.Path); path != "" {
		parts = append(parts, "clientRequestPath_like: "+strconv.Quote("%"+path+"%"))
	}
	limit := filter.Limit
	if limit < 1 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}

	queryWithDetails := fmt.Sprintf(`query TinyCloudRequests($zoneTag: string, $start: Time, $before: Time, $limit: Int!) {
  viewer {
    zones(filter: {zoneTag: $zoneTag}) {
      requests: httpRequestsAdaptive(
        limit: $limit
        filter: {%s}
        orderBy: [datetime_DESC]
      ) {
        datetime
        clientRequestHTTPHost
        clientRequestHTTPMethodName
        clientRequestPath
        clientRequestQuery
        edgeResponseStatus
        clientIP
        clientCountryName
        userAgent
        userAgentBrowser
        userAgentOS
        clientDeviceType
        cacheStatus
        originResponseDurationMs
      }
    }
  }
}`, strings.Join(parts, ", "))

	queryCore := fmt.Sprintf(`query TinyCloudRequests($zoneTag: string, $start: Time, $before: Time, $limit: Int!) {
  viewer {
    zones(filter: {zoneTag: $zoneTag}) {
      requests: httpRequestsAdaptive(
        limit: $limit
        filter: {%s}
        orderBy: [datetime_DESC]
      ) {
        datetime
        clientRequestHTTPHost
        clientRequestHTTPMethodName
        clientRequestPath
        clientRequestQuery
        edgeResponseStatus
        clientIP
        clientCountryName
        userAgent
        userAgentBrowser
        userAgentOS
        clientDeviceType
        cacheStatus
      }
    }
  }
}`, strings.Join(parts, ", "))

	variables := map[string]any{
		"zoneTag": zoneID,
		"start":   start.UTC().Format(time.RFC3339),
		"before":  filter.Before.UTC().Format(time.RFC3339),
		"limit":   limit,
	}

	raw, err := c.graphQLPost(ctx, token, queryWithDetails, variables)
	if err != nil {
		if !shouldRetryRequestQuery(err) {
			return nil, err
		}
		raw, err = c.graphQLPost(ctx, token, queryCore, variables)
		if err != nil {
			return nil, err
		}
	}

	var response zoneRequestsResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("decode cloudflare requests response: %w", err)
	}
	if len(response.Data.Viewer.Zones) == 0 {
		return nil, nil
	}

	rows := response.Data.Viewer.Zones[0].Requests
	out := make([]RequestEntry, 0, len(rows))
	for _, item := range rows {
		datetime, err := time.Parse(time.RFC3339Nano, item.Datetime)
		if err != nil {
			continue
		}
		out = append(out, RequestEntry{
			Datetime:    datetime,
			Host:        strings.ToLower(item.ClientRequestHTTPHost),
			Method:      item.ClientRequestHTTPMethod,
			Path:        emptyFallback(item.ClientRequestPath, "/"),
			Query:       item.ClientRequestQuery,
			Status:      item.EdgeResponseStatus,
			IP:          item.ClientIP,
			Country:     item.ClientCountryName,
			UserAgent:   item.UserAgent,
			Browser:     item.UserAgentBrowser,
			OS:          item.UserAgentOS,
			Device:      item.ClientDeviceType,
			CacheStatus: item.CacheStatus,
			DurationMS:  item.OriginResponseDurationMS,
		})
	}
	return out, nil
}
