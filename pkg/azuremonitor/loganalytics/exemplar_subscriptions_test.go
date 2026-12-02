package loganalytics

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/types"
	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/utils"
)

const testOperationID = "d958cc15dfc4fbaafeb3f5d8a04e3d01"

// armServer stands in for Azure Monitor's subscription list and subscription-scope correlation API.
// Subscriptions are listed in the order given, which is unsorted on purpose.
type armServer struct {
	subscriptions []string
	// listStatus, when set, makes the subscription list fail with this status.
	listStatus int
	// statuses makes a subscription's correlation request fail with this status.
	statuses map[string]int
	// resources is what a subscription's correlation request lists on its first page.
	resources map[string][]string
	// pageTwo, when set for a subscription, makes its first page point at a nextLink whose second
	// page lists these resources.
	pageTwo map[string][]string
	// pageSize, when set, lists subscriptions this many per page, linked by nextLink.
	pageSize int
	mu       sync.Mutex
	probes   map[string]int // correlation requests per subscription
	lists    int
}

func (a *armServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")

	if strings.HasSuffix(r.URL.Path, "/subscriptions") {
		a.lists++
		if a.listStatus != 0 {
			w.WriteHeader(a.listStatus)
			_, _ = io.WriteString(w, `{"error":{"code":"AuthorizationFailed"}}`)
			return
		}
		page := 1
		if p := r.URL.Query().Get("page"); p != "" {
			page, _ = strconv.Atoi(p)
		}
		subs := a.subscriptions
		body := map[string]any{}
		if a.pageSize > 0 {
			start := min((page-1)*a.pageSize, len(subs))
			end := min(start+a.pageSize, len(subs))
			subs = subs[start:end]
			if end < len(a.subscriptions) {
				body["nextLink"] = fmt.Sprintf("https://management.azure.com/subscriptions?api-version=%s&page=%d", utils.SubscriptionsApiVersion, page+1)
			}
		}
		value := make([]map[string]string, 0, len(subs))
		for _, s := range subs {
			value = append(value, map[string]string{"subscriptionId": s})
		}
		body["value"] = value
		raw, _ := json.Marshal(body)
		_, _ = w.Write(raw)
		return
	}

	// Correlation path: /subscriptions/{sub}/providers/microsoft.insights/transactions/{op}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	sub, op := parts[1], parts[5]
	a.probes[sub]++
	if code, ok := a.statuses[sub]; ok {
		w.WriteHeader(code)
		_, _ = io.WriteString(w, `{"error":{"code":"AuthorizationFailed"}}`)
		return
	}

	properties := map[string]any{"resources": a.resources[sub]}
	if r.URL.Query().Get("page") == "2" {
		properties["resources"] = a.pageTwo[sub]
	} else if _, ok := a.pageTwo[sub]; ok {
		// The host is ignored: the client keeps only the path and query of a nextLink.
		properties["nextLink"] = fmt.Sprintf("https://management.azure.com/subscriptions/%s/providers/microsoft.insights/transactions/%s?page=2", sub, op)
	}
	raw, _ := json.Marshal(map[string]any{"properties": properties})
	_, _ = w.Write(raw)
}

func newArmServer(subscriptions ...string) *armServer {
	return &armServer{
		subscriptions: subscriptions,
		statuses:      map[string]int{},
		resources:     map[string][]string{},
		pageTwo:       map[string][]string{},
		probes:        map[string]int{},
	}
}

// armDsInfo points the Azure Monitor service at arm. Discovery needs no other service.
func armDsInfo(arm *httptest.Server) types.DatasourceInfo {
	return types.DatasourceInfo{Services: map[string]types.DatasourceService{
		"Azure Monitor": {URL: arm.URL, HTTPClient: arm.Client()},
	}}
}

func componentIn(sub, name string) string {
	return "/subscriptions/" + sub + "/resourceGroups/rg/providers/microsoft.insights/components/" + name
}

func TestDiscoverExemplarComponent(t *testing.T) {
	t.Run("the first subscription in ID order that lists the component wins", func(t *testing.T) {
		arm := newArmServer("sub-b", "sub-a")
		arm.resources["sub-a"] = []string{componentIn("sub-a", "app-a")}
		arm.resources["sub-b"] = []string{componentIn("sub-b", "app-b")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-a", got)
		require.Equal(t, 1, arm.probes["sub-a"])
		require.Equal(t, 0, arm.probes["sub-b"], "the walk stops at the first subscription that lists the component")
	})

	t.Run("404 and 403 subscriptions are passed over", func(t *testing.T) {
		arm := newArmServer("sub-c", "sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusNotFound
		arm.statuses["sub-b"] = http.StatusForbidden
		arm.resources["sub-c"] = []string{componentIn("sub-c", "app-c")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-c", got)
		require.Equal(t, map[string]int{"sub-a": 1, "sub-b": 1, "sub-c": 1}, arm.probes)
	})

	t.Run("subscriptions on later pages are searched", func(t *testing.T) {
		arm := newArmServer("sub-1", "sub-2", "sub-3")
		arm.pageSize = 1
		arm.statuses["sub-1"] = http.StatusNotFound
		arm.statuses["sub-2"] = http.StatusNotFound
		arm.resources["sub-3"] = []string{componentIn("sub-3", "app-3")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-3", got)
		require.Equal(t, 3, arm.lists, "one list request per page")
	})

	t.Run("the not-found error counts subscriptions on every page", func(t *testing.T) {
		arm := newArmServer("sub-1", "sub-2", "sub-3")
		arm.pageSize = 2
		for _, s := range arm.subscriptions {
			arm.statuses[s] = http.StatusNotFound
		}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "in the 3 subscriptions this identity can read")
		require.Equal(t, 2, arm.lists)
	})

	t.Run("a trace that no readable subscription lists is an error that says what was checked", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusNotFound
		arm.resources["sub-b"] = nil
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s was not found in the 2 subscriptions this identity can read. "+
			"It may be in a subscription this identity cannot see", testOperationID))
	})

	t.Run("subscriptions this identity cannot read are counted in the error", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusForbidden
		arm.statuses["sub-b"] = http.StatusNotFound
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, fmt.Sprintf("trace %s was not found in the 1 subscriptions this identity can read. "+
			"It may be in one of the 1 subscriptions it cannot query for transactions, so this search cannot check their components", testOperationID))
	})

	t.Run("every subscription is probed, with no limit on how many", func(t *testing.T) {
		var subs []string
		for i := 1; i <= 12; i++ {
			subs = append(subs, fmt.Sprintf("sub-%02d", i))
		}
		arm := newArmServer(subs...)
		for _, s := range subs {
			arm.statuses[s] = http.StatusNotFound
		}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "in the 12 subscriptions this identity can read")
		for _, s := range subs {
			require.Equal(t, 1, arm.probes[s], "subscription %s should be probed once", s)
		}
	})

	t.Run("no subscription readable for transactions is an error", func(t *testing.T) {
		arm := newArmServer("sub-a", "sub-b")
		arm.statuses["sub-a"] = http.StatusForbidden
		arm.statuses["sub-b"] = http.StatusForbidden
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s cannot be searched: this identity cannot read transactions in any of the 2 subscriptions it can see", testOperationID))
	})

	t.Run("an identity that can see no subscriptions gets its own error", func(t *testing.T) {
		arm := newArmServer()
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s cannot be searched: this identity can see no subscriptions", testOperationID))
	})

	t.Run("a service-wide failure stops the walk with an error", func(t *testing.T) {
		for _, code := range []int{http.StatusTooManyRequests, http.StatusInternalServerError} {
			t.Run(http.StatusText(code), func(t *testing.T) {
				arm := newArmServer("sub-a", "sub-b")
				arm.statuses["sub-a"] = code
				armSvr := httptest.NewServer(arm)
				defer armSvr.Close()

				_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
				require.ErrorContains(t, err, "subscription sub-a check failed")
				require.Equal(t, 0, arm.probes["sub-b"], "the walk stopped at sub-a")
			})
		}
	})

	t.Run("a failed subscription list is an error", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.listStatus = http.StatusForbidden
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.ErrorContains(t, err, "could not list subscriptions")
		require.Empty(t, arm.probes)
	})

	t.Run("a subscription whose correlation lists only non-component resources does not hold the trace", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.resources["sub-a"] = []string{
			"/subscriptions/sub-a/resourceGroups/rg/providers/Microsoft.Storage/storageAccounts/acct",
		}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.EqualError(t, err, fmt.Sprintf("trace %s was not found in the 1 subscriptions this identity can read. "+
			"It may be in a subscription this identity cannot see", testOperationID))
	})

	t.Run("the walk follows nextLink pages", func(t *testing.T) {
		arm := newArmServer("sub-a")
		arm.pageTwo["sub-a"] = []string{componentIn("sub-a", "app-a")}
		armSvr := httptest.NewServer(arm)
		defer armSvr.Close()

		got, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), testOperationID, log.DefaultLogger)
		require.NoError(t, err)
		require.Equal(t, "sub-a", got)
	})

	t.Run("without an Azure Monitor client discovery is an error", func(t *testing.T) {
		_, err := discoverTraceSubscription(context.Background(), types.DatasourceInfo{}, testOperationID, log.DefaultLogger)
		require.EqualError(t, err, "azure monitor client is not configured")
	})

	t.Run("a missing or invalid operation ID is an error", func(t *testing.T) {
		armSvr := httptest.NewServer(newArmServer("sub-a"))
		defer armSvr.Close()

		_, err := discoverTraceSubscription(context.Background(), armDsInfo(armSvr), "", log.DefaultLogger)
		require.EqualError(t, err, "trace exemplar lookup needs an operation ID")
		_, err = discoverTraceSubscription(context.Background(), armDsInfo(armSvr), "not-hex", log.DefaultLogger)
		require.EqualError(t, err, "operation ID for trace exemplar lookup must be 1 to 64 hex characters")
	})
}
