package healthmodels

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/utils"
)

const ARMApiVersion = "2026-12-01-preview"
const DataPlaneAPIVersion = "2026-10-01-preview"
const maxPages = 50

// fetchError distinguishes request failures from response validation errors.
type fetchError struct{ error }

func (err fetchError) Unwrap() error { return err.error }

func ValidateEndpoint(endpoint, configuredURL string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	allowed, allowedErr := url.Parse(configuredURL)
	if err != nil || allowedErr != nil || allowed.Hostname() == "" || u.Scheme != "https" ||
		u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		(u.Port() != "" && u.Port() != "443") || strings.Contains(u.EscapedPath(), "%") {
		return nil, fmt.Errorf("the Health Models data-plane endpoint must be an HTTPS URL in the configured Cloud Health environment")
	}
	host, expected := strings.ToLower(u.Hostname()), strings.ToLower(allowed.Hostname())
	if host != expected && !strings.HasSuffix(host, "."+expected) {
		return nil, fmt.Errorf("the Health Models data-plane endpoint is outside the configured Cloud Health environment")
	}
	for _, part := range strings.Split(u.Path, "/") {
		if part == "." || part == ".." {
			return nil, fmt.Errorf("the Health Models data-plane endpoint must not contain relative path segments")
		}
	}
	return u, nil
}

func requestURL(base, path string, params url.Values) (*url.URL, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("a valid HTTPS service URL is required for Health Models")
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u = u.JoinPath(path)
	u.RawQuery = params.Encode()
	return u, nil
}

func getJSON(ctx context.Context, client *http.Client, target *url.URL, result any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return fetchError{backend.DownstreamError(err)}
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			log.DefaultLogger.Warn("Failed to close Health Models response body", "err", err)
		}
	}()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		return fetchError{backend.DownstreamError(fmt.Errorf("read Health Models response: %w", err))}
	}
	if res.StatusCode < http.StatusOK || res.StatusCode >= http.StatusMultipleChoices {
		err := utils.CreateResponseErrorFromStatusCode(res.StatusCode, res.Status, body)
		if res.StatusCode >= http.StatusBadRequest && res.StatusCode < 600 {
			return fetchError{err}
		}
		return err
	}
	if err := json.Unmarshal(body, result); err != nil {
		return backend.PluginError(fmt.Errorf("decode Health Models response: %w", err))
	}
	return nil
}

func getPages(ctx context.Context, client *http.Client, initial *url.URL) ([]json.RawMessage, error) {
	var records []json.RawMessage
	seen := make(map[string]bool)
	current := initial
	for {
		if seen[current.String()] {
			return nil, backend.DownstreamErrorf("Health Models pagination repeated a page")
		}
		seen[current.String()] = true
		var page struct {
			Value    []json.RawMessage `json:"value"`
			NextLink string            `json:"nextLink"`
		}
		if err := getJSON(ctx, client, current, &page); err != nil {
			return nil, err
		}
		if page.Value == nil {
			return nil, backend.DownstreamErrorf("Health Models list response must contain a value array")
		}
		records = append(records, page.Value...)
		if page.NextLink == "" {
			return records, nil
		}
		reference, err := url.Parse(page.NextLink)
		if err != nil {
			return nil, backend.DownstreamError(fmt.Errorf("invalid Health Models nextLink: %w", err))
		}
		next := current.ResolveReference(reference)
		if next.Scheme != initial.Scheme || next.Host != initial.Host ||
			next.User != nil || next.Fragment != "" || !strings.EqualFold(next.EscapedPath(), initial.EscapedPath()) {
			return nil, backend.DownstreamErrorf("Health Models nextLink must stay on the original endpoint and operation")
		}
		if !reference.IsAbs() && reference.Host == "" {
			params := next.Query()
			for key, values := range initial.Query() {
				if _, exists := params[key]; !exists {
					params[key] = values
				}
			}
			next.RawQuery = params.Encode()
		}
		if len(seen) >= maxPages {
			return nil, backend.DownstreamErrorf("Health Models pagination exceeded %d pages", maxPages)
		}
		current = next
	}
}
