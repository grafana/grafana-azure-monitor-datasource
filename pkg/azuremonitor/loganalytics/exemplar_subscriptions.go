package loganalytics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/grafana/grafana-plugin-sdk-go/backend/log"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/types"
	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/utils"
)

// correlationAPIVersion is the transactions API version getCorrelationWorkspaces uses.
const correlationAPIVersion = "2019-10-17-preview"

// armFailure is an Azure Monitor request that did not return a usable response. status is the HTTP
// status, or 0 when no response was received.
type armFailure struct {
	status int
	err    error
}

func (e *armFailure) Error() string { return e.err.Error() }

func (e *armFailure) Unwrap() error { return e.err }

// serviceWide reports whether the failure would affect every subscription: no response, an
// authentication failure, throttling, or a server error.
func (e *armFailure) serviceWide() bool {
	return e.status == 0 || e.status == http.StatusUnauthorized || e.status == http.StatusTooManyRequests || e.status/100 == 5
}

// isServiceWide reports whether err is an Azure Monitor failure that would affect every subscription.
func isServiceWide(err error) bool {
	var failure *armFailure
	return errors.As(err, &failure) && failure.serviceWide()
}

// getARM sends a GET to an Azure Monitor URL and returns the body of a 2xx response. Other statuses
// are returned as an *armFailure that carries the status.
func getARM(ctx context.Context, svc types.DatasourceService, requestURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, &armFailure{err: err}
	}
	res, err := svc.HTTPClient.Do(req)
	if err != nil {
		return nil, &armFailure{err: fmt.Errorf("could not reach Azure Monitor: %w", err)}
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, &armFailure{err: fmt.Errorf("azure monitor response could not be read: %w", err)}
	}
	if res.StatusCode/100 != 2 {
		snippet := body
		if len(snippet) > 300 {
			snippet = snippet[:300]
		}
		return nil, &armFailure{
			status: res.StatusCode,
			err:    fmt.Errorf("request returned %s: %s", res.Status, strings.TrimSpace(string(snippet))),
		}
	}
	return body, nil
}

// listSubscriptionIDs returns the subscription IDs on the first page of the ARM subscription list,
// sorted by ID. Later pages are not read.
// listSubscriptionIDs returns every subscription the identity can see, sorted, following nextLink pages.
func listSubscriptionIDs(ctx context.Context, svc types.DatasourceService) ([]string, error) {
	baseURL, err := url.Parse(svc.URL)
	if err != nil || baseURL.Host == "" {
		return nil, fmt.Errorf("invalid Azure Monitor URL")
	}
	var ids []string
	next := fmt.Sprintf("%s/subscriptions?api-version=%s", strings.TrimRight(svc.URL, "/"), utils.SubscriptionsApiVersion)
	for next != "" {
		body, err := getARM(ctx, svc, next)
		if err != nil {
			return nil, err
		}
		var page struct {
			Value []struct {
				SubscriptionID string `json:"subscriptionId"`
			} `json:"value"`
			NextLink string `json:"nextLink"`
		}
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("subscription list could not be decoded: %w", err)
		}
		for _, v := range page.Value {
			if v.SubscriptionID != "" {
				ids = append(ids, v.SubscriptionID)
			}
		}
		next = ""
		if page.NextLink != "" {
			next, err = rebaseNextLink(baseURL, page.NextLink)
			if err != nil {
				return nil, err
			}
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// correlationResources returns the resources listed by the transactions API, following nextLink
// pages. first is the URL of the first page, including its api-version query.
func correlationResources(ctx context.Context, svc types.DatasourceService, first string) ([]string, error) {
	baseURL, err := url.Parse(svc.URL)
	if err != nil || baseURL.Host == "" {
		return nil, fmt.Errorf("invalid Azure Monitor URL")
	}
	var resources []string
	next := first
	for next != "" {
		body, err := getARM(ctx, svc, next)
		if err != nil {
			return nil, err
		}
		var data AzureCorrelationAPIResponse
		if err := json.Unmarshal(body, &data); err != nil {
			return nil, fmt.Errorf("correlation response could not be decoded: %w", err)
		}
		resources = append(resources, data.Properties.Resources...)
		next = ""
		if data.Properties.NextLink != nil && *data.Properties.NextLink != "" {
			next, err = rebaseNextLink(baseURL, *data.Properties.NextLink)
			if err != nil {
				return nil, err
			}
		}
	}
	return resources, nil
}

// listsComponent reports whether resources include an Application Insights component. Other
// resource types are ignored.
func listsComponent(resources []string) bool {
	for _, r := range resources {
		if strings.Contains(strings.ToLower(r), "/providers/microsoft.insights/components/") {
			return true
		}
	}
	return false
}

// subscriptionHasTrace asks subscription-scope correlation whether the subscription has operationID in
// an Application Insights component. A 403 or 404 comes back as an *armFailure.
func subscriptionHasTrace(ctx context.Context, svc types.DatasourceService, subscription, operationID string) (bool, error) {
	first := fmt.Sprintf("%s/subscriptions/%s/providers/microsoft.insights/transactions/%s?api-version=%s",
		strings.TrimRight(svc.URL, "/"), url.PathEscape(subscription), operationID, correlationAPIVersion)
	resources, err := correlationResources(ctx, svc, first)
	if err != nil {
		return false, err
	}
	return listsComponent(resources), nil
}

// subscriptionWalk is the outcome of asking every subscription about one trace.
type subscriptionWalk struct {
	// subscription is the first subscription whose correlation lists a component holding the trace, or
	// "" when none does.
	subscription string
	// total is the number of subscriptions listed.
	total int
	// checked is the number of subscriptions that answered, including 404 and empty lists.
	checked int
	// notReadable is the number of subscriptions that answered 403.
	notReadable int
}

// walkSubscriptionsForTrace asks subscription-scope correlation about every subscription, in ID order,
// and returns the first subscription that holds the trace. A 403 means this identity cannot read the
// subscription's transactions, so the subscription is counted as not readable. A 404 or an empty list
// means the subscription did not index the trace. The walk stops at the first match.
// A failure that would affect every subscription stops the walk with an error.
func walkSubscriptionsForTrace(ctx context.Context, svc types.DatasourceService, operationID string, logger log.Logger) (subscriptionWalk, error) {
	subscriptions, err := listSubscriptionIDs(ctx, svc)
	if err != nil {
		return subscriptionWalk{}, fmt.Errorf("could not list subscriptions: %w", err)
	}
	walk := subscriptionWalk{total: len(subscriptions)}
	for _, subscription := range subscriptions {
		found, err := subscriptionHasTrace(ctx, svc, subscription, operationID)
		if err != nil {
			var failure *armFailure
			if errors.As(err, &failure) && failure.status == http.StatusForbidden {
				walk.notReadable++
				logger.Debug("exemplar subscription not readable", "subscription", subscription)
				continue
			}
			if isServiceWide(err) {
				return subscriptionWalk{}, fmt.Errorf("subscription %s check failed: %w", subscription, err)
			}
			logger.Debug("exemplar subscription check did not confirm the trace", "subscription", subscription, "err", err)
		}
		if found {
			walk.subscription = subscription
			return walk, nil
		}
	}
	walk.checked = walk.total - walk.notReadable
	return walk, nil
}
