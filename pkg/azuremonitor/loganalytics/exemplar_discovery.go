package loganalytics

import (
	"context"
	"fmt"
	"regexp"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/open-feature/go-sdk/openfeature"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/types"
)

// exemplarComponentDiscoveryFlag gates component discovery for trace exemplars that have no
// default subscription. Defaults to off, where exemplar queries use the default subscription.
const exemplarComponentDiscoveryFlag = "grafana-azure-monitor-datasource.exemplar-component-discovery"

// operationIDPattern limits operation IDs to hex before they are placed in a URL.
var operationIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{1,64}$`)

// exemplarComponentDiscoveryEnabled evaluates the discovery flag at call time. Flag values can
// change during a session, so the result is not cached.
func exemplarComponentDiscoveryEnabled(ctx context.Context) bool {
	return openfeature.NewDefaultClient().Boolean(ctx, exemplarComponentDiscoveryFlag, false, openfeature.TransactionContext(ctx))
}

// discoverExemplarComponent returns the resource ID of an Application Insights component that holds
// operationID. It asks subscription-scope correlation about each subscription this identity can see
// (see walkSubscriptionsForTrace). Application Insights indexes traces by subscription, so a trace
// that has not been indexed is not found this way.
func discoverExemplarComponent(ctx context.Context, dsInfo types.DatasourceInfo, operationID string, logger log.Logger) (string, error) {
	if operationID == "" {
		return "", backend.DownstreamError(fmt.Errorf("trace exemplar lookup needs an operation ID"))
	}
	if !operationIDPattern.MatchString(operationID) {
		return "", backend.DownstreamError(fmt.Errorf("operation ID for trace exemplar lookup must be 1 to 64 hex characters"))
	}
	svc, ok := dsInfo.Services["Azure Monitor"]
	if !ok || svc.HTTPClient == nil {
		return "", backend.DownstreamError(fmt.Errorf("azure monitor client is not configured"))
	}

	walk, err := walkSubscriptionsForTrace(ctx, svc, operationID, logger)
	if err != nil {
		return "", backend.DownstreamError(err)
	}
	if walk.component != "" {
		return walk.component, nil
	}
	return "", backend.DownstreamError(notFoundError(operationID, walk))
}

// notFoundError explains why the walk found no component, using the counts from the walk.
func notFoundError(operationID string, walk subscriptionWalk) error {
	if walk.total == 0 {
		return fmt.Errorf("trace %s cannot be searched: this identity can see no subscriptions", operationID)
	}
	if walk.checked == 0 {
		return fmt.Errorf("trace %s cannot be searched: this identity can read transactions in none of the %d subscriptions it can see",
			operationID, walk.total)
	}
	return fmt.Errorf("trace %s was not found: checked %d subscriptions, %d were not readable by this identity. "+
		"Application Insights finds traces only after they are indexed. Select the relevant Application Insights resource to search for the operation ID directly",
		operationID, walk.checked, walk.notReadable)
}
