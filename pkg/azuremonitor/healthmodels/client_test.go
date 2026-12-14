package healthmodels

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/stretchr/testify/require"
)

const testAudience = "https://data.cloudhealth.azure.com"
const testEndpoint = "https://model-1.data.cloudhealth.azure.com"

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func jsonResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Status: fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

func TestValidateEndpoint(t *testing.T) {
	for _, endpoint := range []string{testAudience, testEndpoint, testEndpoint + "/models/model-1", testEndpoint + ":443"} {
		_, err := ValidateEndpoint(endpoint, testAudience)
		require.NoError(t, err, endpoint)
	}
	for _, endpoint := range []string{
		"", "http://model-1.data.cloudhealth.azure.com", "https://data.cloudhealth.azure.com.attacker.test",
		testEndpoint + ":8443", testEndpoint + "?token=value", testEndpoint + "#fragment",
		"https://user@model-1.data.cloudhealth.azure.com", testEndpoint + "/../other", testEndpoint + "/%2e%2e/other",
	} {
		_, err := ValidateEndpoint(endpoint, testAudience)
		require.Error(t, err, endpoint)
	}
	_, err := ValidateEndpoint("https://model.custom.example", "https://custom.example")
	require.NoError(t, err)
}

func TestGetPages(t *testing.T) {
	for _, tt := range []struct {
		name     string
		nextLink string
		expected url.Values
	}{
		{"query relative", "?nextMarker=second", url.Values{"api-version": {DataPlaneAPIVersion}, "startAt": {"start"}, "endAt": {"end"}, "nextMarker": {"second"}}},
		{"path relative", "transitions?nextMarker=second", url.Values{"api-version": {DataPlaneAPIVersion}, "startAt": {"start"}, "endAt": {"end"}, "nextMarker": {"second"}}},
		{"relative override", "?api-version=next&nextMarker=second", url.Values{"api-version": {"next"}, "startAt": {"start"}, "endAt": {"end"}, "nextMarker": {"second"}}},
		{"absolute", testEndpoint + "/api/entities/child-entity/transitions?nextMarker=second", url.Values{"nextMarker": {"second"}}},
		{"absolute with different path casing", testEndpoint + "/api/Entities/CHILD-ENTITY/transitions?nextMarker=second", url.Values{"nextMarker": {"second"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			initial, err := url.Parse(testEndpoint + "/api/entities/child-entity/transitions?api-version=" + DataPlaneAPIVersion + "&startAt=start&endAt=end")
			require.NoError(t, err)
			requests := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				if requests == 1 {
					body, err := json.Marshal(map[string]any{"value": []any{map[string]string{"newState": "Healthy"}}, "nextLink": tt.nextLink})
					require.NoError(t, err)
					return jsonResponse(200, string(body)), nil
				}
				require.Equal(t, tt.expected, req.URL.Query())
				return jsonResponse(200, `{"value":[{"newState":"Unhealthy"}]}`), nil
			})}
			records, err := getPages(context.Background(), client, initial)
			require.NoError(t, err)
			require.Len(t, records, 2)
			require.Equal(t, 2, requests)
		})
	}
}

func TestGetPagesRejectsInvalidContinuations(t *testing.T) {
	initial, err := url.Parse(testEndpoint + "/api/entities/child-entity/transitions")
	require.NoError(t, err)
	for _, next := range []string{
		"https://attacker.test/api/entities/child-entity/transitions",
		"/api/entities/other-entity/transitions", "?repeat=true", "#fragment", "%invalid",
	} {
		t.Run(next, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				body, err := json.Marshal(map[string]any{"value": []any{}, "nextLink": next})
				require.NoError(t, err)
				return jsonResponse(200, string(body)), nil
			})}
			_, err := getPages(context.Background(), client, initial)
			require.Error(t, err)
			require.Equal(t, backend.ErrorSourceDownstream, backend.ErrorResponseWithErrorSource(err).ErrorSource)
			require.LessOrEqual(t, calls, 2)
		})
	}
}

func TestGetPagesRejectsTruncationAndMalformedLists(t *testing.T) {
	initial, err := url.Parse(testEndpoint + "/api/entities/child-entity/transitions")
	require.NoError(t, err)
	for _, mode := range []string{"limit", "missing", "null", "wrong type"} {
		t.Run(mode, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				body := fmt.Sprintf(`{"value":[],"nextLink":"?page=%d"}`, calls)
				switch mode {
				case "missing":
					body = `{}`
				case "null":
					body = `{"value":null}`
				case "wrong type":
					body = `{"value":{}}`
				}
				return jsonResponse(200, body), nil
			})}
			_, err := getPages(context.Background(), client, initial)
			require.Error(t, err)
			expectedSource := backend.ErrorSourceDownstream
			if mode == "wrong type" {
				expectedSource = backend.ErrorSourcePlugin
			}
			require.Equal(t, expectedSource, backend.ErrorResponseWithErrorSource(err).ErrorSource)
			if mode == "limit" {
				require.ErrorContains(t, err, "exceeded")
				require.Equal(t, maxPages, calls)
			}
		})
	}
}
