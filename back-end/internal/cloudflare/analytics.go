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

// UsageGroup is one hostname's traffic for one hour.
type UsageGroup struct {
	Hostname string
	Hour     time.Time
	Requests int64
	Bytes    int64
	Visits   int64
}

type graphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables,omitempty"`
}

type graphQLResponse struct {
	Data struct {
		Viewer struct {
			Zones []struct {
				Groups []struct {
					Count int64 `json:"count"`
					Sum   struct {
						Visits            int64 `json:"visits"`
						EdgeResponseBytes int64 `json:"edgeResponseBytes"`
					} `json:"sum"`
					Dimensions struct {
						DatetimeHour          string `json:"datetimeHour"`
						ClientRequestHTTPHost string `json:"clientRequestHTTPHost"`
					} `json:"dimensions"`
				} `json:"groups"`
			} `json:"zones"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// ZoneUsage returns hourly request, byte and visit totals for the given
// hostnames in one zone. Cloudflare's adaptive HTTP dataset is sampled, so the
// values are estimates rather than billing-grade counters.
func (c *Client) ZoneUsage(ctx context.Context, token, zoneID string, hostnames []string, start, end time.Time) ([]UsageGroup, error) {
	filtered := make([]string, 0, len(hostnames))
	for _, hostname := range hostnames {
		hostname = strings.ToLower(strings.TrimSpace(hostname))
		if hostname != "" {
			filtered = append(filtered, hostname)
		}
	}
	if len(filtered) == 0 {
		return nil, nil
	}

	orFilters := make([]string, 0, len(filtered))
	for _, hostname := range filtered {
		orFilters = append(orFilters, "{clientRequestHTTPHost: "+strconv.Quote(hostname)+"}")
	}
	query := fmt.Sprintf(`query TinyCloudUsage($zoneTag: string, $start: Time, $end: Time) {
  viewer {
    zones(filter: {zoneTag: $zoneTag}) {
      groups: httpRequestsAdaptiveGroups(
        limit: 10000
        filter: {
          datetime_geq: $start
          datetime_lt: $end
          requestSource: "eyeball"
          OR: [%s]
        }
        orderBy: [datetimeHour_ASC]
      ) {
        count
        sum { visits edgeResponseBytes }
        dimensions { datetimeHour clientRequestHTTPHost }
      }
    }
  }
}`, strings.Join(orFilters, ", "))

	payload, err := json.Marshal(graphQLRequest{
		Query: query,
		Variables: map[string]any{
			"zoneTag": zoneID,
			"start":   start.UTC().Format(time.RFC3339),
			"end":     end.UTC().Format(time.RFC3339),
		},
	})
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

	var response graphQLResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, &APIError{
			Status:  res.StatusCode,
			Message: "Cloudflare analytics returned a non-JSON response",
			Method:  http.MethodPost,
			Path:    "/graphql",
		}
	}

	if res.StatusCode < 200 || res.StatusCode >= 300 {
		message := "Cloudflare analytics request failed"
		if len(response.Errors) > 0 && response.Errors[0].Message != "" {
			message = response.Errors[0].Message
		}
		if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("%w: %s", ErrAnalyticsUnauthorized, redactToken(message))
		}
		return nil, &APIError{
			Status:  res.StatusCode,
			Message: redactToken(message),
			Method:  http.MethodPost,
			Path:    "/graphql",
		}
	}

	if len(response.Errors) > 0 {
		messages := make([]string, 0, len(response.Errors))
		for _, item := range response.Errors {
			if item.Message != "" {
				messages = append(messages, item.Message)
			}
		}
		message := strings.Join(messages, "; ")
		lower := strings.ToLower(message)
		if strings.Contains(lower, "not authorized") ||
			strings.Contains(lower, "unauthorized") ||
			strings.Contains(lower, "permission") ||
			strings.Contains(lower, "authentication") {
			return nil, fmt.Errorf("%w: %s", ErrAnalyticsUnauthorized, redactToken(message))
		}
		return nil, fmt.Errorf("cloudflare analytics: %s", redactToken(message))
	}

	if len(response.Data.Viewer.Zones) == 0 {
		return nil, nil
	}

	groups := make([]UsageGroup, 0, len(response.Data.Viewer.Zones[0].Groups))
	for _, item := range response.Data.Viewer.Zones[0].Groups {
		hour, err := time.Parse(time.RFC3339Nano, item.Dimensions.DatetimeHour)
		if err != nil {
			continue
		}
		hostname := strings.ToLower(item.Dimensions.ClientRequestHTTPHost)
		if hostname == "" {
			continue
		}
		groups = append(groups, UsageGroup{
			Hostname: hostname,
			Hour:     hour,
			Requests: item.Count,
			Bytes:    item.Sum.EdgeResponseBytes,
			Visits:   item.Sum.Visits,
		})
	}
	return groups, nil
}

// IsAnalyticsUnauthorized reports the common "token lacks Analytics Read"
// failure so the UI can show an actionable message.
func IsAnalyticsUnauthorized(err error) bool {
	return errors.Is(err, ErrAnalyticsUnauthorized)
}
