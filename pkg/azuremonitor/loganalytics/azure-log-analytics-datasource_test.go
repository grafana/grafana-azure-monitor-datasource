package loganalytics

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/kinds/dataquery"
	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/types"
	"github.com/grafana/grafana-azure-sdk-go/v2/azcredentials"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/httpclient"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

func TestBuildLogAnalyticsQuery(t *testing.T) {
	fromStart := time.Date(2018, 3, 15, 13, 0, 0, 0, time.UTC).In(time.Local)
	timeRange := backend.TimeRange{From: fromStart, To: fromStart.Add(34 * time.Minute)}
	svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		var correlationRes AzureCorrelationAPIResponse
		if strings.Contains(r.URL.Path, "test-op-id") {
			correlationRes = AzureCorrelationAPIResponse{
				ID:   "/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1",
				Name: "guid-1",
				Type: "microsoft.insights/transactions",
				Properties: AzureCorrelationAPIResponseProperties{
					Resources: []string{
						"/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1",
					},
					NextLink: nil,
				},
			}
		} else if strings.Contains(r.URL.Path, "op-id-multi") {
			correlationRes = AzureCorrelationAPIResponse{
				ID:   "/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1",
				Name: "guid-1",
				Type: "microsoft.insights/transactions",
				Properties: AzureCorrelationAPIResponseProperties{
					Resources: []string{
						"/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1",
						"/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r2",
					},
					NextLink: nil,
				},
			}
		} else if strings.Contains(r.URL.Path, "op-id-non-overlapping") {
			correlationRes = AzureCorrelationAPIResponse{
				ID:   "/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1",
				Name: "guid-1",
				Type: "microsoft.insights/transactions",
				Properties: AzureCorrelationAPIResponseProperties{
					Resources: []string{
						"/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1",
						"/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r3",
					},
					NextLink: nil,
				},
			}
		}
		err := json.NewEncoder(w).Encode(correlationRes)
		if err != nil {
			t.Errorf("failed to encode correlation API response")
		}
	}))

	provider := httpclient.NewProvider(httpclient.ProviderOptions{Timeout: &httpclient.DefaultTimeoutOptions})
	client, err := provider.New()
	if err != nil {
		t.Errorf("failed to create fake client")
	}

	appInsightsRegExp, err := regexp.Compile("(?i)providers/microsoft.insights/components")
	if err != nil {
		t.Error("failed to compile reg: %w", err)
	}

	tests := []struct {
		name                   string
		fromAlert              bool
		basicLogsEnabled       bool
		queryModel             backend.DataQuery
		azureLogAnalyticsQuery *AzureLogAnalyticsQuery
		Err                    require.ErrorAssertionFunc
	}{
		{
			name:      "Query with macros should be interpolated",
			fromAlert: false,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resource":     "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace",
							"query":        "Perf | where $__timeFilter() | where $__contains(Computer, 'comp1','comp2') | summarize avg(CounterValue) by bin(TimeGenerated, $__interval), Computer",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: new(AzureLogAnalyticsQuery{
				RefID:        "A",
				ResultFormat: dataquery.ResultFormatTimeSeries,
				URL:          "v1/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace/query",
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resource":     "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace",
							"query":        "Perf | where $__timeFilter() | where $__contains(Computer, 'comp1','comp2') | summarize avg(CounterValue) by bin(TimeGenerated, $__interval), Computer",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				Query:            "Perf | where ['TimeGenerated'] >= datetime('2018-03-15T13:00:00Z') and ['TimeGenerated'] <= datetime('2018-03-15T13:34:00Z') | where ['Computer'] in ('comp1','comp2') | summarize avg(CounterValue) by bin(TimeGenerated, 34000ms), Computer",
				Resources:        []string{"/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace"},
				TimeRange:        timeRange,
				QueryType:        dataquery.AzureQueryTypeLogAnalytics,
				AppInsightsQuery: false,
				DashboardTime:    false,
			}),
			Err: require.NoError,
		},
		{
			name:      "Legacy queries with a workspace GUID should use workspace-centric url",
			fromAlert: false,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"workspace":    "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
							"query":        "Perf",
							"resultFormat": "%s"
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: new(AzureLogAnalyticsQuery{
				RefID:        "A",
				ResultFormat: dataquery.ResultFormatTimeSeries,
				URL:          "v1/workspaces/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/query",
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"workspace":    "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
							"query":        "Perf",
							"resultFormat": "%s"
						}
					}`, dataquery.ResultFormatTimeSeries),
				Query:            "Perf",
				Resources:        []string{},
				QueryType:        dataquery.AzureQueryTypeLogAnalytics,
				AppInsightsQuery: false,
				DashboardTime:    false,
			}),
			Err: require.NoError,
		},
		{
			name:      "Legacy workspace queries with a resource URI (from a template variable) should use resource-centric url",
			fromAlert: false,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"workspace":    "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace",
							"query":        "Perf",
							"resultFormat": "%s"
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: new(AzureLogAnalyticsQuery{
				RefID:        "A",
				ResultFormat: dataquery.ResultFormatTimeSeries,
				URL:          "v1/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace/query",
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"workspace":    "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace",
							"query":        "Perf",
							"resultFormat": "%s"
						}
					}`, dataquery.ResultFormatTimeSeries),
				Query:            "Perf",
				Resources:        []string{},
				QueryType:        dataquery.AzureQueryTypeLogAnalytics,
				AppInsightsQuery: false,
				DashboardTime:    false,
			}),
			Err: require.NoError,
		},
		{
			name:      "Queries with multiple resources",
			fromAlert: false,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resource":     "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace",
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: new(AzureLogAnalyticsQuery{
				RefID:        "A",
				ResultFormat: dataquery.ResultFormatTimeSeries,
				URL:          "v1/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace/query",
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resource":     "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace",
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				Query:            "Perf",
				Resources:        []string{"/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace"},
				QueryType:        dataquery.AzureQueryTypeLogAnalytics,
				AppInsightsQuery: false,
				DashboardTime:    false,
			}),
			Err: require.NoError,
		},
		{
			name:      "Query with multiple resources",
			fromAlert: false,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace",  "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace2"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: new(AzureLogAnalyticsQuery{
				RefID:        "A",
				ResultFormat: dataquery.ResultFormatTimeSeries,
				URL:          "v1/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace/query",
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace",  "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace2"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				Query:            "Perf",
				Resources:        []string{"/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace", "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace2"},
				TimeRange:        timeRange,
				QueryType:        dataquery.AzureQueryTypeLogAnalytics,
				AppInsightsQuery: false,
				DashboardTime:    false,
			}),
			Err: require.NoError,
		},
		{
			name:      "Query that uses dashboard time",
			fromAlert: false,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": true,
							"timeColumn":	"TimeGenerated"
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: new(AzureLogAnalyticsQuery{
				RefID:        "A",
				ResultFormat: dataquery.ResultFormatTimeSeries,
				URL:          "v1/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace/query",
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": true,
							"timeColumn":	"TimeGenerated"
						}
					}`, dataquery.ResultFormatTimeSeries),
				Query:            "Perf",
				Resources:        []string{"/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/AppInsightsTestDataWorkspace"},
				TimeRange:        timeRange,
				QueryType:        dataquery.AzureQueryTypeLogAnalytics,
				AppInsightsQuery: false,
				DashboardTime:    true,
				TimeColumn:       "TimeGenerated",
			}),
			Err: require.NoError,
		},
		{
			name:             "Basic Logs query",
			fromAlert:        false,
			basicLogsEnabled: true,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/TestDataWorkspace"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": true,
							"timeColumn":	"TimeGenerated",
							"basicLogsQuery": true
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: new(AzureLogAnalyticsQuery{
				RefID:        "A",
				ResultFormat: dataquery.ResultFormatTimeSeries,
				URL:          "v1/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/TestDataWorkspace/search",
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/TestDataWorkspace"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": true,
							"timeColumn":	"TimeGenerated",
							"basicLogsQuery": true
						}
					}`, dataquery.ResultFormatTimeSeries),
				Query:            "Perf",
				Resources:        []string{"/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/TestDataWorkspace"},
				TimeRange:        timeRange,
				QueryType:        dataquery.AzureQueryTypeLogAnalytics,
				AppInsightsQuery: false,
				DashboardTime:    true,
				BasicLogs:        true,
				TimeColumn:       "TimeGenerated",
			}),
			Err: require.NoError,
		},
		{
			name:             "Basic Logs query with multiple resources",
			fromAlert:        false,
			basicLogsEnabled: true,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/TestDataWorkspace1", "/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/TestDataWorkspace2"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": true,
							"timeColumn":	"TimeGenerated",
							"basicLogsQuery": true
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: nil,
			Err:                    require.Error,
		},
		{
			name:             "Basic Logs query with non LA workspace resources",
			fromAlert:        false,
			basicLogsEnabled: true,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": true,
							"timeColumn":	"TimeGenerated",
							"basicLogsQuery": true
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: nil,
			Err:                    require.Error,
		},
		{
			name:             "Basic Logs query from alerts",
			fromAlert:        true,
			basicLogsEnabled: true,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": true,
							"timeColumn":	"TimeGenerated",
							"basicLogsQuery": true
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: nil,
			Err:                    require.Error,
		},
		{
			name:             "Basic Logs query fails if basicLogsEnabled is set to false",
			fromAlert:        true,
			basicLogsEnabled: false,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1"],
							"query":        "Perf",
							"resultFormat": "%s",
							"dashboardTime": true,
							"timeColumn":   "TimeGenerated",
							"basicLogsQuery": true
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: nil,
			Err:                    require.Error,
		},

		{
			name:      "Detects App Insights resource queries",
			fromAlert: false,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.Insights/components/AppInsightsTestDataWorkspace"],
							"query":        "Perf | where $__timeFilter() | where $__contains(Computer, 'comp1','comp2') | summarize avg(CounterValue) by bin(TimeGenerated, $__interval), Computer",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: new(AzureLogAnalyticsQuery{
				RefID:        "A",
				ResultFormat: dataquery.ResultFormatTimeSeries,
				URL:          "v1/apps/AppInsightsTestDataWorkspace/query",
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.Insights/components/AppInsightsTestDataWorkspace"],
							"query":        "Perf | where $__timeFilter() | where $__contains(Computer, 'comp1','comp2') | summarize avg(CounterValue) by bin(TimeGenerated, $__interval), Computer",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				Query:            "Perf | where ['TimeGenerated'] >= datetime('2018-03-15T13:00:00Z') and ['TimeGenerated'] <= datetime('2018-03-15T13:34:00Z') | where ['Computer'] in ('comp1','comp2') | summarize avg(CounterValue) by bin(TimeGenerated, 34000ms), Computer",
				Resources:        []string{"/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.Insights/components/AppInsightsTestDataWorkspace"},
				TimeRange:        timeRange,
				QueryType:        dataquery.AzureQueryTypeLogAnalytics,
				AppInsightsQuery: true,
				DashboardTime:    false,
			}),
			Err: require.NoError,
		},
		{
			name:      "Detects App Insights resource queries (case insensitive)",
			fromAlert: false,
			queryModel: backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/microsoft.insights/components/AppInsightsTestDataWorkspace"],
							"query":        "Perf | where $__timeFilter() | where $__contains(Computer, 'comp1','comp2') | summarize avg(CounterValue) by bin(TimeGenerated, $__interval), Computer",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				RefID:     "A",
				TimeRange: timeRange,
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			},
			azureLogAnalyticsQuery: new(AzureLogAnalyticsQuery{
				RefID:        "A",
				ResultFormat: dataquery.ResultFormatTimeSeries,
				URL:          "v1/apps/AppInsightsTestDataWorkspace/query",
				JSON: fmt.Appendf(nil, `{
						"queryType": "Azure Log Analytics",
						"azureLogAnalytics": {
							"resources":     ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/microsoft.insights/components/AppInsightsTestDataWorkspace"],
							"query":        "Perf | where $__timeFilter() | where $__contains(Computer, 'comp1','comp2') | summarize avg(CounterValue) by bin(TimeGenerated, $__interval), Computer",
							"resultFormat": "%s",
							"dashboardTime": false
						}
					}`, dataquery.ResultFormatTimeSeries),
				Query:            "Perf | where ['TimeGenerated'] >= datetime('2018-03-15T13:00:00Z') and ['TimeGenerated'] <= datetime('2018-03-15T13:34:00Z') | where ['Computer'] in ('comp1','comp2') | summarize avg(CounterValue) by bin(TimeGenerated, 34000ms), Computer",
				Resources:        []string{"/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/microsoft.insights/components/AppInsightsTestDataWorkspace"},
				TimeRange:        timeRange,
				QueryType:        dataquery.AzureQueryTypeLogAnalytics,
				AppInsightsQuery: true,
				DashboardTime:    false,
			}),
			Err: require.NoError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dsInfo := types.DatasourceInfo{
				Services: map[string]types.DatasourceService{
					"Azure Monitor": {URL: svr.URL, HTTPClient: client},
				},
				JSONData: map[string]any{
					"azureLogAnalyticsSameAs": false,
					"basicLogsEnabled":        tt.basicLogsEnabled, // Use the value from the current test case
				},
			}
			query, err := buildLogAnalyticsQuery(tt.queryModel, dsInfo, appInsightsRegExp, tt.fromAlert)
			tt.Err(t, err)
			if diff := cmp.Diff(tt.azureLogAnalyticsQuery, query); diff != "" {
				t.Errorf("Result mismatch (-want +got): \n%s", diff)
			}
		})
	}
}

func TestBuildLogAnalyticsQueryRequiresMatchingTierSetting(t *testing.T) {
	tests := []struct {
		name                 string
		logTierJSON          string
		basicLogsEnabled     bool
		auxiliaryLogsEnabled bool
		expectedEnabled      bool
		expectedError        string
	}{
		{
			name:             "legacy query uses Basic Logs setting",
			basicLogsEnabled: true,
			expectedEnabled:  true,
		},
		{
			name:                 "legacy query is not enabled by Auxiliary Logs setting",
			auxiliaryLogsEnabled: true,
			expectedEnabled:      false,
			expectedError:        "Basic Logs queries are disabled for this data source",
		},
		{
			name:             "Basic query uses Basic Logs setting",
			logTierJSON:      `, "logTier": "Basic"`,
			basicLogsEnabled: true,
			expectedEnabled:  true,
		},
		{
			name:                 "Basic query is not enabled by Auxiliary Logs setting",
			logTierJSON:          `, "logTier": "Basic"`,
			auxiliaryLogsEnabled: true,
			expectedEnabled:      false,
			expectedError:        "Basic Logs queries are disabled for this data source",
		},
		{
			name:                 "Auxiliary query uses Auxiliary Logs setting",
			logTierJSON:          `, "logTier": "Auxiliary"`,
			auxiliaryLogsEnabled: true,
			expectedEnabled:      true,
		},
		{
			name:             "Auxiliary query is not enabled by Basic Logs setting",
			logTierJSON:      `, "logTier": "Auxiliary"`,
			basicLogsEnabled: true,
			expectedEnabled:  false,
			expectedError:    "Auxiliary Logs queries are disabled for this data source",
		},
		{
			name:                 "unknown tier is disabled",
			logTierJSON:          `, "logTier": "Unknown"`,
			basicLogsEnabled:     true,
			auxiliaryLogsEnabled: true,
			expectedEnabled:      false,
			expectedError:        `unsupported Logs query tier "Unknown"`,
		},
	}

	appInsightsRegExp := regexp.MustCompile("(?i)providers/microsoft.insights/components")

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query := backend.DataQuery{
				JSON: fmt.Appendf(nil, `{
					"queryType": "Azure Log Analytics",
					"azureLogAnalytics": {
						"resources": ["/subscriptions/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/resourceGroups/cloud-datasources/providers/Microsoft.OperationalInsights/workspaces/TestDataWorkspace"],
						"query": "Perf",
						"resultFormat": "table",
						"basicLogsQuery": true%s
					}
				}`, tt.logTierJSON),
				RefID:     "A",
				QueryType: string(dataquery.AzureQueryTypeLogAnalytics),
			}
			dsInfo := types.DatasourceInfo{
				JSONData: map[string]any{
					"basicLogsEnabled":     tt.basicLogsEnabled,
					"auxiliaryLogsEnabled": tt.auxiliaryLogsEnabled,
				},
			}

			result, err := buildLogAnalyticsQuery(query, dsInfo, appInsightsRegExp, false)
			if !tt.expectedEnabled {
				require.EqualError(t, err, tt.expectedError)
				require.Nil(t, result)
				return
			}

			require.NoError(t, err)
			require.True(t, result.BasicLogs)
			require.Contains(t, result.URL, "/search")
		})
	}
}

func TestGetUsageQueryStart(t *testing.T) {
	to := time.Date(2026, 9, 11, 0, 0, 0, 0, time.UTC)
	from := to.Add(-10 * 24 * time.Hour)
	basicTier := dataquery.AzureLogsQueryLogTierBasic
	auxiliaryTier := dataquery.AzureLogsQueryLogTierAuxiliary

	tests := []struct {
		name     string
		logTier  *dataquery.AzureLogsQueryLogTier
		expected time.Time
	}{
		{
			name:     "legacy usage requests retain the Basic Logs eight day limit",
			expected: to.Add(-8 * 24 * time.Hour),
		},
		{
			name:     "explicit Basic usage requests retain the eight day limit",
			logTier:  &basicTier,
			expected: to.Add(-8 * 24 * time.Hour),
		},
		{
			name:     "Auxiliary usage requests retain the full dashboard range",
			logTier:  &auxiliaryTier,
			expected: from,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.expected, getUsageQueryStart(from, to, tt.logTier))
		})
	}
}

func TestLogAnalyticsCreateRequest(t *testing.T) {
	ctx := context.Background()
	url := "http://ds/"

	t.Run("creates a request", func(t *testing.T) {
		ds := AzureLogAnalyticsDatasource{}
		req, err := ds.createRequest(ctx, url, &AzureLogAnalyticsQuery{
			Resources:        []string{"r"},
			Query:            "Perf",
			DashboardTime:    false,
			AppInsightsQuery: false,
		})
		require.NoError(t, err)
		if req.URL.String() != url {
			t.Errorf("Expecting %s, got %s", url, req.URL.String())
		}
		expectedHeaders := http.Header{"Content-Type": []string{"application/json"}}
		if !cmp.Equal(req.Header, expectedHeaders) {
			t.Errorf("Unexpected HTTP headers: %v", cmp.Diff(req.Header, expectedHeaders))
		}
		expectedBody := `{"query":"Perf"}`
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		if !cmp.Equal(string(body), expectedBody) {
			t.Errorf("Unexpected Body: %v", cmp.Diff(string(body), expectedBody))
		}
	})

	t.Run("creates a request with multiple resources", func(t *testing.T) {
		ds := AzureLogAnalyticsDatasource{}
		req, err := ds.createRequest(ctx, url, &AzureLogAnalyticsQuery{
			Resources:        []string{"/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.OperationalInsights/workspaces/r1", "/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.OperationalInsights/workspaces/r2"},
			Query:            "Perf",
			QueryType:        dataquery.AzureQueryTypeLogAnalytics,
			AppInsightsQuery: false,
			DashboardTime:    false,
		})
		require.NoError(t, err)
		expectedBody := `{"query":"Perf","workspaces":["/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.OperationalInsights/workspaces/r1","/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.OperationalInsights/workspaces/r2"]}`
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		if !cmp.Equal(string(body), expectedBody) {
			t.Errorf("Unexpected Body: %v", cmp.Diff(string(body), expectedBody))
		}
	})

	t.Run("creates a request with timerange from dashboard", func(t *testing.T) {
		ds := AzureLogAnalyticsDatasource{}
		from := time.Now()
		to := from.Add(3 * time.Hour)
		req, err := ds.createRequest(ctx, url, &AzureLogAnalyticsQuery{
			Resources: []string{"/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.OperationalInsights/workspaces/r1", "/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.OperationalInsights/workspaces/r2"},
			Query:     "Perf",
			QueryType: dataquery.AzureQueryTypeLogAnalytics,
			TimeRange: backend.TimeRange{
				From: from,
				To:   to,
			},
			AppInsightsQuery: false,
			DashboardTime:    true,
			TimeColumn:       "TimeGenerated",
		})
		require.NoError(t, err)
		expectedBody := fmt.Sprintf(`{"query":"Perf","query_datetimescope_column":"TimeGenerated","query_datetimescope_from":"%s","query_datetimescope_to":"%s","timespan":"%s/%s","workspaces":["/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.OperationalInsights/workspaces/r1","/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.OperationalInsights/workspaces/r2"]}`, from.Format(time.RFC3339), to.Format(time.RFC3339), from.Format(time.RFC3339), to.Format(time.RFC3339))
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		if !cmp.Equal(string(body), expectedBody) {
			t.Errorf("Unexpected Body: %v", cmp.Diff(string(body), expectedBody))
		}
	})

	t.Run("correctly passes multiple resources for traces queries", func(t *testing.T) {
		ds := AzureLogAnalyticsDatasource{}
		from := time.Now()
		to := from.Add(3 * time.Hour)
		req, err := ds.createRequest(ctx, url, &AzureLogAnalyticsQuery{
			Resources: []string{"/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1", "/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r2"},
			QueryType: dataquery.AzureQueryTypeAzureTraces,
			TimeRange: backend.TimeRange{
				From: from,
				To:   to,
			},
			AppInsightsQuery: true,
			DashboardTime:    true,
			TimeColumn:       "timestamp",
		})
		require.NoError(t, err)
		expectedBody := fmt.Sprintf(`{"applications":["/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1"],"query":"","query_datetimescope_column":"timestamp","query_datetimescope_from":"%s","query_datetimescope_to":"%s","timespan":"%s/%s"}`, from.Format(time.RFC3339), to.Format(time.RFC3339), from.Format(time.RFC3339), to.Format(time.RFC3339))
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		if !cmp.Equal(string(body), expectedBody) {
			t.Errorf("Unexpected Body: %v", cmp.Diff(string(body), expectedBody))
		}
	})

	t.Run("correctly classifies resources as workspaces when matching criteria", func(t *testing.T) {
		ds := AzureLogAnalyticsDatasource{}
		req, err := ds.createRequest(ctx, url, &AzureLogAnalyticsQuery{
			Resources:        []string{"/subscriptions/test-sub/resourceGroups/test-rg/providers/microsoft.operationalInsights/workSpaces/ws1", "microsoft.operationalInsights/workspaces/ws2"}, // Note different casings and partial paths
			Query:            "Perf",
			QueryType:        dataquery.AzureQueryTypeLogAnalytics,
			AppInsightsQuery: false,
			DashboardTime:    false,
		})
		require.NoError(t, err)
		expectedBody := `{"query":"Perf","workspaces":["/subscriptions/test-sub/resourceGroups/test-rg/providers/microsoft.operationalInsights/workSpaces/ws1","microsoft.operationalInsights/workspaces/ws2"]}` // Expecting resources to be classified as workspaces
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		if !cmp.Equal(string(body), expectedBody) {
			t.Errorf("Unexpected Body: %v", cmp.Diff(string(body), expectedBody))
		}
	})

	t.Run("correctly passes multiple resources not classified as workspaces", func(t *testing.T) {
		ds := AzureLogAnalyticsDatasource{}
		req, err := ds.createRequest(ctx, url, &AzureLogAnalyticsQuery{
			Resources:        []string{"/subscriptions/test-sub/resourceGroups/test-rg/providers/SomeOtherService/serviceInstances/r1", "/subscriptions/test-sub/resourceGroups/test-rg/providers/SomeOtherService/serviceInstances/r2"},
			Query:            "Perf",
			QueryType:        dataquery.AzureQueryTypeLogAnalytics,
			AppInsightsQuery: false,
			DashboardTime:    false,
		})
		require.NoError(t, err)
		expectedBody := `{"query":"Perf","resources":["/subscriptions/test-sub/resourceGroups/test-rg/providers/SomeOtherService/serviceInstances/r1","/subscriptions/test-sub/resourceGroups/test-rg/providers/SomeOtherService/serviceInstances/r2"]}`
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		if !cmp.Equal(string(body), expectedBody) {
			t.Errorf("Unexpected Body: %v", cmp.Diff(string(body), expectedBody))
		}
	})

	t.Run("correctly passes multiple application insights resources in a logs query", func(t *testing.T) {
		ds := AzureLogAnalyticsDatasource{}
		req, err := ds.createRequest(ctx, url, &AzureLogAnalyticsQuery{
			Resources:        []string{"/subscriptions/test-sub/resourceGroups/test-rg/providers/microsoft.insights/components/r1", "/subscriptions/test-sub/resourceGroups/test-rg/providers/microsoft.insights/components/r2"},
			Query:            "Perf",
			QueryType:        dataquery.AzureQueryTypeLogAnalytics,
			AppInsightsQuery: true,
			DashboardTime:    false,
		})
		require.NoError(t, err)
		expectedBody := `{"applications":["/subscriptions/test-sub/resourceGroups/test-rg/providers/microsoft.insights/components/r1","/subscriptions/test-sub/resourceGroups/test-rg/providers/microsoft.insights/components/r2"],"query":"Perf"}`
		body, err := io.ReadAll(req.Body)
		require.NoError(t, err)
		if !cmp.Equal(string(body), expectedBody) {
			t.Errorf("Unexpected Body: %v", cmp.Diff(string(body), expectedBody))
		}
	})

	t.Run("returns error for AppInsights traces query with empty resources", func(t *testing.T) {
		ds := AzureLogAnalyticsDatasource{}
		_, err := ds.createRequest(ctx, url, &AzureLogAnalyticsQuery{
			Resources:        []string{}, // Empty resources
			Query:            "traces",
			QueryType:        dataquery.AzureQueryTypeAzureTraces,
			AppInsightsQuery: true,
			DashboardTime:    false,
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "no resources specified for Azure traces Application Insights query")
	})
}

func Test_executeQueryErrorWithDifferentLogAnalyticsCreds(t *testing.T) {
	ds := AzureLogAnalyticsDatasource{}
	dsInfo := types.DatasourceInfo{
		Services: map[string]types.DatasourceService{
			"Azure Log Analytics": {URL: "http://ds"},
		},
		JSONData: map[string]any{
			"azureLogAnalyticsSameAs": false,
		},
	}
	ctx := context.Background()
	query := &AzureLogAnalyticsQuery{
		TimeRange: backend.TimeRange{},
	}
	t.Run("errors with azureLogAnalyticsSameAs set to false (boolean)", func(t *testing.T) {
		_, err := ds.executeQuery(ctx, query, dsInfo, &http.Client{}, dsInfo.Services["Azure Log Analytics"].URL)
		if err == nil {
			t.Fatal("expecting an error")
		}
		if !strings.Contains(err.Error(), "credentials for Log Analytics are no longer supported") {
			t.Error("expecting the error to inform of bad credentials")
		}
	})

	t.Run("errors with azureLogAnalyticsSameAs set to false (boolean)", func(t *testing.T) {
		dsInfo.JSONData["azureLogAnalyticsSameAs"] = "false"
		_, err := ds.executeQuery(ctx, query, dsInfo, &http.Client{}, dsInfo.Services["Azure Log Analytics"].URL)
		if err == nil {
			t.Fatal("expecting an error")
		}
		if !strings.Contains(err.Error(), "credentials for Log Analytics are no longer supported") {
			t.Error("expecting the error to inform of bad credentials")
		}
	})
}

type warnRecorder struct {
	log.Logger
	warns [][]any
}

func (r *warnRecorder) Warn(_ string, args ...any) {
	r.warns = append(r.warns, args)
}

func Test_executeQueryTimeSeriesWideFrameLimit(t *testing.T) {
	svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{"tables":[{"name":"PrimaryResult",
			"columns":[{"name":"TimeGenerated","type":"datetime"},{"name":"Computer","type":"string"},{"name":"Count","type":"long"}],
			"rows":[["2026-01-01T00:00:00Z","a",1],["2026-01-01T00:01:00Z","b",2],["2026-01-01T00:02:00Z","c",3]]}]}`))
		require.NoError(t, err)
	}))
	t.Cleanup(svr.Close)

	query := &AzureLogAnalyticsQuery{
		RefID:        "A",
		ResultFormat: dataquery.ResultFormatTimeSeries,
		QueryType:    dataquery.AzureQueryTypeLogAnalytics,
		JSON:         []byte(`{}`),
		Query:        "Heartbeat",
	}

	tests := []struct {
		name       string
		cellLimit  int64
		wantType   data.FrameType
		wantFields int
		wantNotice bool
	}{
		{
			name:       "wide frame under the limit",
			cellLimit:  wideFrameCellLimit,
			wantType:   data.FrameTypeTimeSeriesWide,
			wantFields: 4,
		},
		{
			name:       "long table and notice over the limit",
			cellLimit:  11,
			wantType:   data.FrameTypeUnknown,
			wantFields: 3,
			wantNotice: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defaultLimit := wideFrameCellLimit
			wideFrameCellLimit = tt.cellLimit
			t.Cleanup(func() { wideFrameCellLimit = defaultLimit })

			logger := &warnRecorder{Logger: log.NewNullLogger()}
			ds := AzureLogAnalyticsDatasource{Logger: logger}

			res, err := ds.executeQuery(context.Background(), query, types.DatasourceInfo{}, svr.Client(), svr.URL)
			require.NoError(t, err)
			require.NoError(t, res.Error)
			require.Len(t, res.Frames, 1)

			frame := res.Frames[0]
			require.Equal(t, tt.wantType, frame.Meta.Type)
			require.Len(t, frame.Fields, tt.wantFields)
			require.Equal(t, 3, frame.Rows())
			if !tt.wantNotice {
				require.Empty(t, frame.Meta.Notices)
				require.Empty(t, logger.warns)
				return
			}
			require.Len(t, logger.warns, 1)
			require.Equal(t, []any{"rows", 3, "fields", 3, "err"}, logger.warns[0][:5])
			require.ErrorIs(t, logger.warns[0][5].(error), data.ErrorWideFrameTooLarge)
			require.Len(t, frame.Meta.Notices, 1)
			require.Equal(t, data.NoticeSeverityWarning, frame.Meta.Notices[0].Severity)
			require.Contains(t, frame.Meta.Notices[0].Text, data.ErrorWideFrameTooLarge.Error())
		})
	}
}

func Test_exemplarsFeatureToggle(t *testing.T) {
	svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		correlationRes := AzureCorrelationAPIResponse{
			ID:   "/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1",
			Name: "guid-1",
			Type: "microsoft.insights/transactions",
			Properties: AzureCorrelationAPIResponseProperties{
				Resources: []string{
					"/subscriptions/test-sub/resourceGroups/test-rg/providers/Microsoft.Insights/components/r1",
				},
				NextLink: nil,
			},
		}
		err := json.NewEncoder(w).Encode(correlationRes)
		if err != nil {
			t.Errorf("failed to encode correlation API response")
		}
	}))

	provider := httpclient.NewProvider(httpclient.ProviderOptions{Timeout: &httpclient.DefaultTimeoutOptions})
	client, err := provider.New()
	if err != nil {
		t.Errorf("failed to create fake client")
	}

	ds := AzureLogAnalyticsDatasource{}
	dsInfo := types.DatasourceInfo{
		Services: map[string]types.DatasourceService{
			"Azure Log Analytics": {URL: "http://ds"},
			"Azure Monitor":       {URL: svr.URL, HTTPClient: client},
		},
		Settings: types.AzureMonitorSettings{
			SubscriptionId: "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		},
	}

	t.Run("does not error if feature toggle enabled", func(t *testing.T) {
		ctx := context.Background()
		ctx = config.WithGrafanaConfig(ctx, config.NewGrafanaCfg(map[string]string{"GF_INSTANCE_FEATURE_TOGGLES_ENABLE": "azureMonitorPrometheusExemplars"}))
		query := backend.DataQuery{
			JSON: []byte(`{
					"queryType": "traceql",
					"azureTraces": {
						"operationId": "traceid"
					},
					"query":     "traceid"
				}`),
			RefID:     "A",
			QueryType: string(dataquery.AzureQueryTypeTraceExemplar),
		}

		_, err := ds.buildQuery(ctx, query, dsInfo, false)

		require.NoError(t, err)
	})

	t.Run("errors if feature toggle disabled", func(t *testing.T) {
		ctx := context.Background()
		ctx = config.WithGrafanaConfig(ctx, config.NewGrafanaCfg(map[string]string{"GF_INSTANCE_FEATURE_TOGGLES_ENABLE": ""}))
		query := backend.DataQuery{
			JSON: []byte(`{
					"queryType": "traceql",
					"azureTraces": {
						"operationId": "traceid"
					},
					"query":     "traceid"
				}`),
			RefID:     "A",
			QueryType: string(dataquery.AzureQueryTypeTraceExemplar),
		}

		_, err := ds.buildQuery(ctx, query, dsInfo, false)

		require.Error(t, err, "query type unsupported as azureMonitorPrometheusExemplars feature toggle is not enabled")
	})
}

func TestAddTraceDataLinksToFields_EmptyResources(t *testing.T) {
	dsInfo := types.DatasourceInfo{
		Services: map[string]types.DatasourceService{
			"Azure Monitor": {},
		},
		JSONData: map[string]any{
			"azureLogAnalyticsSameAs": false,
		},
	}

	tests := []struct {
		name                string
		queryJSON           string
		expectedErrorString string
	}{
		{
			name: "empty resources array should return error",
			queryJSON: `{
				"queryType": "Azure Traces",
				"azureTraces": {
					"resources": [],
					"resultFormat": "table",
					"traceTypes": ["trace"]
				}
			}`,
			expectedErrorString: "no resources specified for Azure traces data link",
		},
		{
			name: "missing resources field should return error",
			queryJSON: `{
				"queryType": "Azure Traces",
				"azureTraces": {
					"resultFormat": "table",
					"traceTypes": ["trace"]
				}
			}`,
			expectedErrorString: "no resources specified for Azure traces data link",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			query := &AzureLogAnalyticsQuery{
				JSON:         []byte(tt.queryJSON),
				QueryType:    dataquery.AzureQueryTypeAzureTraces,
				ResultFormat: dataquery.ResultFormatTable,
			}

			// Create a mock data frame
			frame := data.NewFrame("test")

			err := addTraceDataLinksToFields(query, "https://portal.azure.com", frame, dsInfo)

			require.Error(t, err)
			require.Contains(t, err.Error(), tt.expectedErrorString)
		})
	}
}

func TestAddDataLinksToFields_TraceExemplar(t *testing.T) {
	dsInfo := types.DatasourceInfo{
		DatasourceUID:  "azure-monitor",
		DatasourceName: "Azure Monitor",
		Services: map[string]types.DatasourceService{
			"Azure Monitor": {},
		},
	}

	jsonResource := "/subscriptions/sub"
	resolvedResource := "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Insights/components/app"
	traceExploreQuery := "union isfuzzy=true AppTraces | where operation_Id == TraceId"
	parentExploreQuery := "union isfuzzy=true AppTraces | where operation_Id == TraceId | where id == ParentId"
	logsExploreQuery := "union isfuzzy=true AppTraces | where operation_Id == TraceId | project *"

	newExemplarQuery := func(resultFormat dataquery.ResultFormat) *AzureLogAnalyticsQuery {
		queryJSON := fmt.Sprintf(`{
			"queryType": "traceql",
			"azureTraces": {
				"resources": [%q],
				"resultFormat": %q,
				"operationId": "trace-id"
			}
		}`, jsonResource, resultFormat)
		return &AzureLogAnalyticsQuery{
			JSON:                    []byte(queryJSON),
			QueryType:               dataquery.AzureQueryTypeTraceExemplar,
			ResultFormat:            resultFormat,
			Resources:               []string{resolvedResource},
			TraceExploreQuery:       traceExploreQuery,
			TraceParentExploreQuery: parentExploreQuery,
			TraceLogsExploreQuery:   logsExploreQuery,
		}
	}

	newTraceFrame := func() *data.Frame {
		return data.NewFrame("trace",
			data.NewField("traceID", nil, []string{"trace-id"}),
			data.NewField("spanID", nil, []string{"span-id"}),
			data.NewField("operationName", nil, []string{"GET /"}),
			data.NewField("serviceName", nil, []string{"frontend"}),
			data.NewField("duration", nil, []float64{1.2}),
		)
	}

	t.Run("trace format does not attach portal query links to every field", func(t *testing.T) {
		frame := newTraceFrame()
		err := addDataLinksToFields(newExemplarQuery(dataquery.ResultFormatTrace), "https://portal.azure.com", frame, dsInfo, "https://portal.azure.com/query")
		require.NoError(t, err)

		require.Equal(t, 0, countFieldLinksByTitle(frame, "View query in Azure Portal"))
		require.Equal(t, 1, countFieldLinksByTitle(frame, "Explore Trace Logs"))
	})

	// Also covers the table-format regression where Explore Trace / Explore Parent Span shared one
	// AzureTraces pointer, so setting TraceParentExploreQuery overwrote the explore-trace payload.
	t.Run("explore links use Azure Traces query type and resolved resources", func(t *testing.T) {
		frame := newTraceFrame()
		err := addDataLinksToFields(newExemplarQuery(dataquery.ResultFormatTable), "https://portal.azure.com", frame, dsInfo, "https://portal.azure.com/query")
		require.NoError(t, err)

		exploreTrace := findInternalAzureQueryByLinkTitle(t, frame, "Explore Trace: ${__data.fields.traceID}")
		require.NotNil(t, exploreTrace.QueryType)
		require.Equal(t, string(dataquery.AzureQueryTypeAzureTraces), *exploreTrace.QueryType)
		require.NotNil(t, exploreTrace.AzureTraces)
		require.Equal(t, []string{resolvedResource}, exploreTrace.AzureTraces.Resources)
		require.NotNil(t, exploreTrace.AzureTraces.Query)
		require.Equal(t, traceExploreQuery, *exploreTrace.AzureTraces.Query)

		exploreParent := findInternalAzureQueryByLinkTitle(t, frame, "Explore Parent Span: ${__data.fields.parentSpanID}")
		require.NotNil(t, exploreParent.QueryType)
		require.Equal(t, string(dataquery.AzureQueryTypeAzureTraces), *exploreParent.QueryType)
		require.NotNil(t, exploreParent.AzureTraces)
		require.Equal(t, []string{resolvedResource}, exploreParent.AzureTraces.Resources)
		require.NotNil(t, exploreParent.AzureTraces.Query)
		require.Equal(t, parentExploreQuery, *exploreParent.AzureTraces.Query)

		exploreLogs := findInternalAzureQueryByLinkTitle(t, frame, "Explore Trace Logs")
		require.NotNil(t, exploreLogs.QueryType)
		require.Equal(t, string(dataquery.AzureQueryTypeLogAnalytics), *exploreLogs.QueryType)
		require.NotNil(t, exploreLogs.AzureLogAnalytics)
		require.Equal(t, []string{resolvedResource}, exploreLogs.AzureLogAnalytics.Resources)
	})
}

func countFieldLinksByTitle(frame *data.Frame, title string) int {
	count := 0
	for _, field := range frame.Fields {
		if field.Config == nil {
			continue
		}
		for _, link := range field.Config.Links {
			if link.Title == title {
				count++
			}
		}
	}
	return count
}

func findInternalAzureQueryByLinkTitle(t *testing.T, frame *data.Frame, title string) dataquery.AzureMonitorQuery {
	t.Helper()
	for _, field := range frame.Fields {
		if field.Config == nil {
			continue
		}
		for _, link := range field.Config.Links {
			if link.Title != title || link.Internal == nil {
				continue
			}
			query, ok := link.Internal.Query.(dataquery.AzureMonitorQuery)
			require.True(t, ok, "expected AzureMonitorQuery on link %q", title)
			return query
		}
	}
	require.FailNow(t, "link not found", "title %q", title)
	return dataquery.AzureMonitorQuery{}
}

func decodeEncodedQuery(t *testing.T, encoded string) string {
	t.Helper()
	gzipped, err := base64.StdEncoding.DecodeString(encoded)
	require.NoError(t, err)
	r, err := gzip.NewReader(bytes.NewReader(gzipped))
	require.NoError(t, err)
	defer func() { require.NoError(t, r.Close()) }()
	decoded, err := io.ReadAll(r)
	require.NoError(t, err)
	return string(decoded)
}

func TestEncodeQuery(t *testing.T) {
	cases := []struct {
		name  string
		query string
	}{
		{name: "empty", query: ""},
		{name: "simple", query: "Heartbeat | take 10"},
		{name: "multiline", query: "Heartbeat\n| where TimeGenerated > ago(1d)\n| summarize count() by Computer"},
		{name: "large", query: strings.Repeat("Heartbeat | where TimeGenerated > ago(1d) | summarize count() by Computer ", 50)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := encodeQuery(tc.query)
			require.NoError(t, err)
			require.Equal(t, tc.query, decodeEncodedQuery(t, encoded))
		})
	}
}

func TestEncodeQueryConcurrent(t *testing.T) {
	// Exercises the gzip.Writer sync.Pool under contention: each goroutine
	// must produce output that decodes back to its own input.
	const goroutines = 64
	const iterations = 32

	var wg sync.WaitGroup
	wg.Add(goroutines)
	for g := 0; g < goroutines; g++ {
		go func(g int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				query := fmt.Sprintf("Heartbeat | where Computer == 'c-%d-%d' | take 10", g, i)
				encoded, err := encodeQuery(query)
				require.NoError(t, err)
				require.Equal(t, query, decodeEncodedQuery(t, encoded))
			}
		}(g)
	}
	wg.Wait()
}

func BenchmarkEncodeQuery(b *testing.B) {
	query := strings.Repeat("Heartbeat | where TimeGenerated > ago(1d) | summarize count() by Computer ", 20)
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := encodeQuery(query); err != nil {
			b.Fatal(err)
		}
	}
}

func Test_executeQueryHonoursRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	timeNow = func() time.Time { return now }
	t.Cleanup(func() { timeNow = time.Now })

	query := &AzureLogAnalyticsQuery{
		RefID:        "A",
		ResultFormat: dataquery.ResultFormatTable,
		QueryType:    dataquery.AzureQueryTypeLogAnalytics,
		JSON:         []byte(`{}`),
		Query:        "Heartbeat",
	}
	throttlingServer := func(t *testing.T, retryAfter string) (*httptest.Server, *atomic.Int32) {
		var calls atomic.Int32
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, err := w.Write([]byte(`{"error":{"code":"ThrottledError","message":"Rate limit of 200 per 30 seconds is exceeded."}}`))
			require.NoError(t, err)
		}))
		t.Cleanup(svr.Close)
		return svr, &calls
	}
	run := func(ds *AzureLogAnalyticsDatasource, svr *httptest.Server) error {
		_, err := ds.executeQuery(context.Background(), query, types.DatasourceInfo{}, svr.Client(), svr.URL)
		return err
	}

	t.Run("sends no request until Retry-After ends", func(t *testing.T) {
		svr, calls := throttlingServer(t, "15")
		ds := &AzureLogAnalyticsDatasource{Logger: log.NewNullLogger()}

		require.ErrorContains(t, run(ds, svr), "429 Too Many Requests")
		now = now.Add(14 * time.Second)
		err := run(ds, svr)
		require.ErrorContains(t, err, "Retry-After")
		require.True(t, backend.IsDownstreamError(err))
		require.Equal(t, int32(1), calls.Load())

		now = now.Add(time.Second)
		require.ErrorContains(t, run(ds, svr), "429 Too Many Requests")
		require.Equal(t, int32(2), calls.Load())
	})

	t.Run("holds for at most a minute", func(t *testing.T) {
		svr, calls := throttlingServer(t, "3600")
		ds := &AzureLogAnalyticsDatasource{Logger: log.NewNullLogger()}

		require.Error(t, run(ds, svr))
		now = now.Add(59 * time.Second)
		require.ErrorContains(t, run(ds, svr), "Retry-After")
		require.Equal(t, int32(1), calls.Load())

		now = now.Add(time.Second)
		require.Error(t, run(ds, svr))
		require.Equal(t, int32(2), calls.Load())
	})

	t.Run("a shorter Retry-After that lands later keeps the longer hold", func(t *testing.T) {
		ds := &AzureLogAnalyticsDatasource{Logger: log.NewNullLogger()}
		longerHold := now.Add(30 * time.Second).UnixNano()
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ds.throttledUntil.Store(longerHold)
			w.Header().Set("Retry-After", "5")
			w.WriteHeader(http.StatusTooManyRequests)
		}))
		t.Cleanup(svr.Close)

		require.ErrorContains(t, run(ds, svr), "429 Too Many Requests")
		now = now.Add(29 * time.Second)
		require.ErrorContains(t, run(ds, svr), "Retry-After")
	})

	t.Run("user-scoped auth sends every request", func(t *testing.T) {
		svr, calls := throttlingServer(t, "15")
		ds := &AzureLogAnalyticsDatasource{Logger: log.NewNullLogger()}
		dsInfo := types.DatasourceInfo{Credentials: &azcredentials.AadCurrentUserCredentials{}}

		for range 3 {
			_, err := ds.executeQuery(context.Background(), query, dsInfo, svr.Client(), svr.URL)
			require.ErrorContains(t, err, "429 Too Many Requests")
		}
		require.Equal(t, int32(3), calls.Load())
	})

	for name, header := range map[string]string{"no Retry-After": "", "a Retry-After that is not seconds": "Fri, 21 Nov 2026 00:00:15 GMT"} {
		t.Run(name+" sends every request", func(t *testing.T) {
			svr, calls := throttlingServer(t, header)
			ds := &AzureLogAnalyticsDatasource{Logger: log.NewNullLogger()}

			for range 3 {
				require.ErrorContains(t, run(ds, svr), "429 Too Many Requests")
			}
			require.Equal(t, int32(3), calls.Load())
		})
	}
}

func Test_executeQueryHoldsWorkspaceNotFound(t *testing.T) {
	notFoundServer := func(t *testing.T, code string) (*httptest.Server, *atomic.Int32) {
		var calls atomic.Int32
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, err := fmt.Fprintf(w, `{"error":{"message":"The workspace could not be found","code":%q}}`, code)
			require.NoError(t, err)
		}))
		t.Cleanup(svr.Close)
		return svr, &calls
	}
	query := &AzureLogAnalyticsQuery{
		RefID:        "A",
		ResultFormat: dataquery.ResultFormatTable,
		QueryType:    dataquery.AzureQueryTypeLogAnalytics,
		URL:          "v1/workspaces/missing/query",
		JSON:         []byte(`{}`),
		Query:        "Heartbeat",
	}
	run := func(ds *AzureLogAnalyticsDatasource, svr *httptest.Server, dsInfo types.DatasourceInfo) error {
		_, err := ds.executeQuery(context.Background(), query, dsInfo, svr.Client(), svr.URL)
		return err
	}

	t.Run("WorkspaceNotFoundError is returned without a new request", func(t *testing.T) {
		svr, calls := notFoundServer(t, "WorkspaceNotFoundError")
		ds := &AzureLogAnalyticsDatasource{Logger: log.NewNullLogger()}

		require.NotContains(t, run(ds, svr, types.DatasourceInfo{}).Error(), "sends no request to Azure")
		for range 2 {
			err := run(ds, svr, types.DatasourceInfo{})
			require.ErrorContains(t, err, "WorkspaceNotFoundError")
			require.ErrorContains(t, err, "sends no request to Azure")
			require.True(t, backend.IsDownstreamError(err))
		}
		require.Equal(t, int32(1), calls.Load())
	})

	t.Run("a 404 for another reason is requested again", func(t *testing.T) {
		svr, calls := notFoundServer(t, "PathNotFoundError")
		ds := &AzureLogAnalyticsDatasource{Logger: log.NewNullLogger()}

		for range 3 {
			require.Error(t, run(ds, svr, types.DatasourceInfo{}))
		}
		require.Equal(t, int32(3), calls.Load())
	})

	t.Run("user-scoped auth is requested again", func(t *testing.T) {
		svr, calls := notFoundServer(t, "WorkspaceNotFoundError")
		ds := &AzureLogAnalyticsDatasource{Logger: log.NewNullLogger()}
		dsInfo := types.DatasourceInfo{Credentials: &azcredentials.AadCurrentUserCredentials{}}

		for range 3 {
			require.Error(t, run(ds, svr, dsInfo))
		}
		require.Equal(t, int32(3), calls.Load())
	})

	t.Run("a missing second workspace does not hold queries for the first", func(t *testing.T) {
		healthy := "/subscriptions/s/resourceGroups/rg/providers/Microsoft.OperationalInsights/workspaces/healthy"
		missing := "/subscriptions/s/resourceGroups/rg/providers/Microsoft.OperationalInsights/workspaces/missing"
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			require.NoError(t, err)
			w.Header().Set("Content-Type", "application/json")
			if strings.Contains(string(body), missing) {
				w.WriteHeader(http.StatusNotFound)
				_, err = w.Write([]byte(`{"error":{"message":"The workspace could not be found","code":"WorkspaceNotFoundError"}}`))
			} else {
				_, err = w.Write([]byte(`{"tables":[{"name":"PrimaryResult","columns":[{"name":"Computer","type":"string"}],"rows":[["a"]]}]}`))
			}
			require.NoError(t, err)
		}))
		t.Cleanup(svr.Close)
		ds := &AzureLogAnalyticsDatasource{Logger: log.NewNullLogger()}
		multi := *query
		multi.URL = getApiURL(healthy, false, false)
		multi.Resources = []string{healthy, missing}
		single := multi
		single.Resources = []string{healthy}

		_, err := ds.executeQuery(context.Background(), &multi, types.DatasourceInfo{}, svr.Client(), svr.URL)
		require.ErrorContains(t, err, "WorkspaceNotFoundError")
		_, err = ds.executeQuery(context.Background(), &single, types.DatasourceInfo{}, svr.Client(), svr.URL)
		require.NoError(t, err)
	})
}

func TestGetCorrelationWorkspaces_FollowsNextLink(t *testing.T) {
	var page2Hits int
	svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "page-2") {
			page2Hits++
			_ = json.NewEncoder(w).Encode(AzureCorrelationAPIResponse{
				Properties: AzureCorrelationAPIResponseProperties{
					Resources: []string{"/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Insights/components/r2"},
				},
			})
			return
		}
		// An absolute nextLink, as ARM returns it, pointing at the same service.
		next := "https://management.azure.com" + "/page-2?$skiptoken=abc"
		_ = json.NewEncoder(w).Encode(AzureCorrelationAPIResponse{
			Properties: AzureCorrelationAPIResponseProperties{
				Resources: []string{"/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Insights/components/r1"},
				NextLink:  &next,
			},
		})
	}))
	defer svr.Close()

	dsInfo := types.DatasourceInfo{
		Services: map[string]types.DatasourceService{
			"Azure Monitor": {URL: svr.URL, HTTPClient: svr.Client()},
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got, err := getCorrelationWorkspaces(ctx, "/subscriptions/sub", map[string]bool{}, dsInfo, "op")
	require.NoError(t, err)
	require.Equal(t, 1, page2Hits)
	_, ok := got["/subscriptions/sub/resourcegroups/rg/providers/microsoft.insights/components/r2"]
	require.True(t, ok, "second page resource missing: %#v", got)
}

func TestGetCorrelationWorkspaces_PageCapAndRepeatedLink(t *testing.T) {
	t.Run("correlation that never ends is an error at the page cap", func(t *testing.T) {
		var hits int
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			// An absolute nextLink. The client keeps its path and places it on the service URL.
			next := "https://" + r.Host + fmt.Sprintf("/page-%d", hits+1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(AzureCorrelationAPIResponse{
				Properties: AzureCorrelationAPIResponseProperties{NextLink: &next},
			})
		}))
		defer svr.Close()

		dsInfo := types.DatasourceInfo{
			Services: map[string]types.DatasourceService{
				"Azure Monitor": {URL: svr.URL, HTTPClient: svr.Client()},
			},
		}
		_, err := getCorrelationWorkspaces(context.Background(), "/subscriptions/sub", map[string]bool{}, dsInfo, "op")
		require.ErrorContains(t, err, fmt.Sprintf("correlation for the trace has more than %d pages", maxCorrelationPages))
		require.True(t, backend.IsDownstreamError(err))
		require.Equal(t, maxCorrelationPages, hits, "the request stops at the cap")
	})

	t.Run("correlation pages that loop are an error", func(t *testing.T) {
		var hits int
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
			next := "https://management.azure.com/page-2"
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(AzureCorrelationAPIResponse{
				Properties: AzureCorrelationAPIResponseProperties{NextLink: &next},
			})
		}))
		defer svr.Close()

		dsInfo := types.DatasourceInfo{
			Services: map[string]types.DatasourceService{
				"Azure Monitor": {URL: svr.URL, HTTPClient: svr.Client()},
			},
		}
		_, err := getCorrelationWorkspaces(context.Background(), "/subscriptions/sub", map[string]bool{}, dsInfo, "op")
		require.ErrorContains(t, err, "correlation pages loop back to")
		require.Equal(t, 2, hits, "the request stops at the first repeated page")
	})
}

func TestRebaseNextLink(t *testing.T) {
	const next = "https://management.azure.com/subscriptions/sub/providers/microsoft.insights/transactions/op?api-version=2019-10-17-preview&$skipToken=abc"

	tests := []struct {
		name       string
		serviceURL string
		want       string
	}{
		{
			name:       "service URL without a path",
			serviceURL: "https://management.azure.com",
			want:       "https://management.azure.com/subscriptions/sub/providers/microsoft.insights/transactions/op?api-version=2019-10-17-preview&$skipToken=abc",
		},
		{
			name:       "service URL with a path keeps it",
			serviceURL: "https://proxy.example.com/azuremonitor",
			want:       "https://proxy.example.com/azuremonitor/subscriptions/sub/providers/microsoft.insights/transactions/op?api-version=2019-10-17-preview&$skipToken=abc",
		},
		{
			name:       "service URL with a trailing slash does not double it",
			serviceURL: "https://proxy.example.com/azuremonitor/",
			want:       "https://proxy.example.com/azuremonitor/subscriptions/sub/providers/microsoft.insights/transactions/op?api-version=2019-10-17-preview&$skipToken=abc",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			baseURL, err := url.Parse(tt.serviceURL)
			require.NoError(t, err)
			got, err := rebaseNextLink(baseURL, next)
			require.NoError(t, err)
			require.Equal(t, tt.want, got.String())
		})
	}
}

// ARM nextLinks usually carry their own api-version. Sending a second one makes ARM answer 400,
// so every request must carry exactly one.
func TestGetCorrelationWorkspaces_NextLinkWithAPIVersion(t *testing.T) {
	const wantAPIVersion = "2019-10-17-preview"
	resource := func(name string) string {
		return "/subscriptions/sub/resourceGroups/rg/providers/Microsoft.Insights/components/" + name
	}
	newServer := func(t *testing.T, hits *int, nextFor func(r *http.Request) *string) *httptest.Server {
		svr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			*hits++
			if got := r.URL.Query()["api-version"]; len(got) != 1 || got[0] != wantAPIVersion {
				http.Error(w, fmt.Sprintf("want exactly one api-version %q, got %v", wantAPIVersion, got), http.StatusBadRequest)
				return
			}
			name := "r1"
			if strings.Contains(r.URL.Path, "page-2") {
				name = "r2"
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(AzureCorrelationAPIResponse{
				Properties: AzureCorrelationAPIResponseProperties{
					Resources: []string{resource(name)},
					NextLink:  nextFor(r),
				},
			})
		}))
		t.Cleanup(svr.Close)
		return svr
	}
	dsInfoFor := func(svr *httptest.Server) types.DatasourceInfo {
		return types.DatasourceInfo{
			Services: map[string]types.DatasourceService{
				"Azure Monitor": {URL: svr.URL, HTTPClient: svr.Client()},
			},
		}
	}

	t.Run("a nextLink that carries api-version is followed with one api-version", func(t *testing.T) {
		var hits int
		svr := newServer(t, &hits, func(r *http.Request) *string {
			if strings.Contains(r.URL.Path, "page-2") {
				return nil
			}
			next := "https://management.azure.com/page-2?$skiptoken=abc&api-version=" + wantAPIVersion
			return &next
		})
		got, err := getCorrelationWorkspaces(context.Background(), "/subscriptions/sub", map[string]bool{}, dsInfoFor(svr), "op")
		require.NoError(t, err)
		require.Equal(t, 2, hits)
		require.Contains(t, got, strings.ToLower(resource("r2")), "second page resource missing: %#v", got)
	})

	t.Run("a nextLink back to the first page is caught on the first repeat", func(t *testing.T) {
		var hits int
		svr := newServer(t, &hits, func(r *http.Request) *string {
			next := "https://management.azure.com" + r.URL.Path + "?api-version=" + wantAPIVersion
			return &next
		})
		_, err := getCorrelationWorkspaces(context.Background(), "/subscriptions/sub", map[string]bool{}, dsInfoFor(svr), "op")
		require.ErrorContains(t, err, "correlation pages loop back to")
		require.Equal(t, 1, hits, "no request is sent for the repeated page")
	})
}

func TestFollowCorrelationPages(t *testing.T) {
	baseURL, err := url.Parse("https://management.azure.com")
	require.NoError(t, err)
	first := baseURL.JoinPath("subscriptions", "sub", "providers", "microsoft.insights", "transactions", "op")
	link := func(s string) *string { return &s }

	t.Run("a nextLink without api-version gets exactly one", func(t *testing.T) {
		var requested []string
		err := followCorrelationPages(baseURL, first, func(requestURL string) (AzureCorrelationAPIResponse, error) {
			requested = append(requested, requestURL)
			var next *string
			if len(requested) == 1 {
				next = link("https://management.azure.com/page-2?$skiptoken=abc")
			}
			return AzureCorrelationAPIResponse{Properties: AzureCorrelationAPIResponseProperties{NextLink: next}}, nil
		})
		require.NoError(t, err)
		require.Len(t, requested, 2)
		for _, r := range requested {
			u, err := url.Parse(r)
			require.NoError(t, err)
			require.Equal(t, []string{"2019-10-17-preview"}, u.Query()["api-version"], r)
		}
		require.Contains(t, requested[1], "/page-2?")
	})

	t.Run("a malformed nextLink is a downstream error", func(t *testing.T) {
		err := followCorrelationPages(baseURL, first, func(string) (AzureCorrelationAPIResponse, error) {
			return AzureCorrelationAPIResponse{Properties: AzureCorrelationAPIResponseProperties{NextLink: link("https://management.azure.com/%zz")}}, nil
		})
		require.ErrorContains(t, err, "invalid correlation nextLink")
		require.True(t, backend.IsDownstreamError(err))
	})

	t.Run("an error from fetch is returned unchanged", func(t *testing.T) {
		fetchErr := errors.New("fetch failed")
		err := followCorrelationPages(baseURL, first, func(string) (AzureCorrelationAPIResponse, error) {
			return AzureCorrelationAPIResponse{}, fetchErr
		})
		require.Same(t, fetchErr, err)
	})
}
