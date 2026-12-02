package loganalytics

import (
	"context"
	"fmt"
	"regexp"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/featureflags"
	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/types"
)

// exemplarComponentDiscoveryFlag gates component discovery for trace exemplars that have no
// default subscription. Defaults to off, where exemplar queries use the default subscription.
const exemplarComponentDiscoveryFlag = "grafana-azure-monitor-datasource.exemplar-component-discovery"

// operationIDPattern limits operation IDs to hex before they are placed in a URL.
var operationIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{1,64}$`)

// exemplarComponentDiscoveryEnabled evaluates the discovery flag against the host's OpenFeature endpoint.
func exemplarComponentDiscoveryEnabled(ctx context.Context) bool {
	return featureflags.IsEnabled(ctx, exemplarComponentDiscoveryFlag, false)
}

// discoverTraceSubscription returns the subscription that holds operationID in an Application Insights
// component. It asks subscription-scope correlation about each subscription this identity can see
// (see walkSubscriptionsForTrace).
func discoverTraceSubscription(ctx context.Context, dsInfo types.DatasourceInfo, operationID string, logger log.Logger) (string, error) {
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
	if walk.subscription != "" {
		return walk.subscription, nil
	}
	return "", backend.DownstreamError(notFoundError(operationID, walk))
}

// notFoundError explains why the walk found no subscription, using the counts from the walk.
func notFoundError(operationID string, walk subscriptionWalk) error {
	if walk.total == 0 {
		return fmt.Errorf("trace %s cannot be searched: this identity can see no subscriptions", operationID)
	}
	if walk.checked == 0 {
		return fmt.Errorf("trace %s cannot be searched: this identity cannot read transactions in any of the %d subscriptions it can see",
			operationID, walk.total)
	}
	if walk.notReadable == 0 {
		return fmt.Errorf("trace %s was not found in the %d subscriptions this identity can read. "+
			"It may be in a subscription this identity cannot see",
			operationID, walk.checked)
	}
	return fmt.Errorf("trace %s was not found in the %d subscriptions this identity can read. "+
		"It may be in one of the %d subscriptions it cannot query for transactions, so this search cannot check their components. "+
		"It may also be in a subscription it cannot see",
		operationID, walk.checked, walk.notReadable)
}
