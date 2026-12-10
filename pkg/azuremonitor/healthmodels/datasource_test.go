package healthmodels

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/types"
)

const testModelID = "/subscriptions/sub-a/resourceGroups/rg/providers/Microsoft.CloudHealth/healthmodels/model-1"

func testQuery(history bool) backend.DataQuery {
	queryType := "Entity Health Snapshot"
	if history {
		queryType = "Entity Health History"
	}
	return backend.DataQuery{RefID: "A", QueryType: types.RouteAzureHealthModels,
		JSON:      json.RawMessage(fmt.Sprintf(`{"subscription":"sub-a","azureHealthModels":{"healthModelResourceId":%q,"queryType":%q}}`, testModelID, queryType)),
		TimeRange: backend.TimeRange{From: time.Date(2026, 11, 24, 22, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 24, 23, 0, 0, 0, time.UTC)}}
}

func armResponse(req *http.Request) (*http.Response, error) {
	switch req.URL.Path {
	case testModelID:
		return jsonResponse(200, fmt.Sprintf(`{"id":%q,"name":"model-1","location":"uksouth","tags":{"keep":"yes"},"properties":{"dataPlaneUri":%q}}`, testModelID, testEndpoint)), nil
	case testModelID + "/entities":
		return jsonResponse(200, `{"value":[{"id":"child-id","name":"child-entity","properties":{"displayName":"Child"}}]}`), nil
	case testModelID + "/relationships":
		return jsonResponse(200, `{"value":[]}`), nil
	default:
		return nil, fmt.Errorf("unexpected ARM operation: %s", req.URL)
	}
}

func testServices(arm, health roundTripFunc) (types.DatasourceInfo, *http.Client) {
	return types.DatasourceInfo{Services: map[string]types.DatasourceService{
		types.RouteAzureMonitor: {URL: "https://management.azure.com", HTTPClient: &http.Client{Transport: arm}},
	}}, &http.Client{Transport: health}
}

func frameRecord(t *testing.T, frame *data.Frame, index int) map[string]any {
	t.Helper()
	values := make(map[string]any, len(frame.Fields))
	for _, field := range frame.Fields {
		values[field.Name] = field.At(index)
	}
	body, err := json.Marshal(values)
	require.NoError(t, err)
	var record map[string]any
	require.NoError(t, json.Unmarshal(body, &record))
	return record
}

func TestBackendQueryResolvesEndpointAndBuildsFrames(t *testing.T) {
	for _, history := range []bool{false, true} {
		for _, fromAlert := range []bool{false, true} {
			t.Run(fmt.Sprintf("history=%t/fromAlert=%t", history, fromAlert), func(t *testing.T) {
				armCalls := 0
				var entityRequest *http.Request
				info, client := testServices(func(req *http.Request) (*http.Response, error) {
					armCalls++
					require.Equal(t, "management.azure.com", req.URL.Host)
					require.Equal(t, ARMApiVersion, req.URL.Query().Get("api-version"))
					require.Equal(t, "2026-11-24T23:00:00Z", req.URL.Query().Get("timestamp"))
					return armResponse(req)
				}, func(req *http.Request) (*http.Response, error) {
					entityRequest = req
					if history {
						return jsonResponse(200, `{"value":[{"previousState":"Unknown","newState":"Healthy","occurredAt":"2026-11-23T00:00:00Z","reason":"keep"}]}`), nil
					}
					return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy","signalInputs":[]}`), nil
				})
				response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(history)}, info, client, testAudience, fromAlert)
				require.NoError(t, err)
				result := response.Responses["A"]
				require.NoError(t, result.Error)
				require.Len(t, result.Frames, 2)
				require.Equal(t, 3, armCalls)
				for _, frame := range result.Frames {
					_, err := frame.MarshalArrow()
					require.NoError(t, err)
					require.Equal(t, data.VisType(data.VisTypeTable), frame.Meta.PreferredVisualization)
					for _, field := range frame.Fields {
						require.NotEqual(t, data.FieldTypeNullableJSON, field.Type())
					}
				}
				require.Equal(t, "model-1.data.cloudhealth.azure.com", entityRequest.URL.Host)
				require.Equal(t, DataPlaneAPIVersion, entityRequest.URL.Query().Get("api-version"))
				require.Equal(t, "application/json", entityRequest.Header.Get("Accept"))
				require.Nil(t, client.CheckRedirect)
				require.Nil(t, info.Services[types.RouteAzureMonitor].HTTPClient.CheckRedirect)
				frame := result.Frames[0]
				record := frameRecord(t, frame, 0)
				require.Equal(t, "A", frame.RefID)
				require.Equal(t, "child-id", record["entityId"])
				require.Equal(t, "child-entity", record["entityName"])
				require.Equal(t, "Child", record["displayName"])
				if history {
					require.Equal(t, "transitions", frame.Name)
					require.Equal(t, "/api/entities/child-entity/transitions", entityRequest.URL.Path)
					require.Equal(t, "2026-11-24T22:00:00Z", entityRequest.URL.Query().Get("startAt"))
					require.Equal(t, "2026-11-24T23:00:00Z", entityRequest.URL.Query().Get("endAt"))
					require.Empty(t, entityRequest.URL.Query().Get("timestamp"))
					require.Equal(t, "2026-11-23T00:00:00Z", record["occurredAt"])
					require.Equal(t, "Unknown", record["previousState"])
					require.Equal(t, "Healthy", record["newState"])
					require.Equal(t, data.FieldTypeTime, frame.Fields[0].Type())
				} else {
					require.Equal(t, "snapshots", frame.Name)
					require.Equal(t, "/api/entities/child-entity", entityRequest.URL.Path)
					require.Equal(t, "2026-11-24T23:00:00Z", entityRequest.URL.Query().Get("timestamp"))
					require.Empty(t, entityRequest.URL.Query().Get("startAt"))
					require.Empty(t, entityRequest.URL.Query().Get("endAt"))
					require.Equal(t, "Healthy", record["healthState"])
					require.Equal(t, "2026-11-24T23:00:00Z", record["timestamp"])
					require.Equal(t, data.FieldTypeTime, frame.Fields[0].Type())
				}
				encoded, err := json.Marshal(frame)
				require.NoError(t, err)
				var serialized struct {
					Schema struct {
						Fields []struct {
							Name string `json:"name"`
							Type string `json:"type"`
						} `json:"fields"`
					} `json:"schema"`
					Data struct {
						Values [][]any `json:"values"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(encoded, &serialized))
				require.Equal(t, "time", serialized.Schema.Fields[0].Type)
				for _, field := range serialized.Schema.Fields[1:] {
					require.Equal(t, "string", field.Type, field.Name)
				}
				expectedTime := testQuery(history).TimeRange.To
				if history {
					expectedTime = time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
				}
				require.Equal(t, float64(expectedTime.UnixMilli()), serialized.Data.Values[0][0])
			})
		}
	}
}

func TestBackendQueryIgnoresLegacyBrowserEndpoint(t *testing.T) {
	info, client := testServices(armResponse, func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "model-1.data.cloudhealth.azure.com" {
			return nil, fmt.Errorf("used browser-supplied endpoint")
		}
		return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
	})
	query := testQuery(false)
	query.JSON = json.RawMessage(strings.Replace(string(query.JSON), `"queryType":`, `"dataplaneUrl":"https://attacker.test","queryType":`, 1))
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{query}, info, client, testAudience, false)
	require.NoError(t, err)
	require.NoError(t, response.Responses["A"].Error)
}

func TestBackendQuerySharesARMResourcesWithinBatch(t *testing.T) {
	for _, mode := range []string{"same model and time", "same time in another zone", "different model", "different time"} {
		t.Run(mode, func(t *testing.T) {
			queries := []backend.DataQuery{testQuery(false), testQuery(true)}
			queries[1].RefID = "B"
			expectedARMCalls := 3
			switch mode {
			case "same time in another zone":
				queries[1].TimeRange.To = queries[1].TimeRange.To.In(time.FixedZone("offset", 3600))
			case "different model":
				queries[1].JSON = json.RawMessage(strings.Replace(string(queries[1].JSON), "model-1", "model-2", 1))
				expectedARMCalls = 6
			case "different time":
				queries[1].TimeRange.To = queries[1].TimeRange.To.Add(time.Minute)
				expectedARMCalls = 6
			}
			armCalls := 0
			var healthCalls atomic.Int32
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				armCalls++
				if strings.HasSuffix(req.URL.Path, "/entities") {
					return jsonResponse(200, `{"value":[{"id":"child-id","name":"child-entity","properties":{"displayName":"Child"}}]}`), nil
				}
				if strings.HasSuffix(req.URL.Path, "/relationships") {
					return jsonResponse(200, `{"value":[]}`), nil
				}
				return jsonResponse(200, fmt.Sprintf(`{"id":%q,"name":"model","properties":{"dataPlaneUri":%q}}`, req.URL.Path, testEndpoint)), nil
			}, func(req *http.Request) (*http.Response, error) {
				healthCalls.Add(1)
				if strings.HasSuffix(req.URL.Path, "/transitions") {
					return jsonResponse(200, `{"value":[]}`), nil
				}
				return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
			})
			ds := &Datasource{}
			for batch := 1; batch <= 2; batch++ {
				response, err := ds.ExecuteTimeSeriesQuery(context.Background(), queries, info, client, testAudience, false)
				require.NoError(t, err)
				for _, refID := range []string{"A", "B"} {
					result := response.Responses[refID]
					require.NoError(t, result.Error)
					require.Len(t, result.Frames, 2)
					for _, frame := range result.Frames {
						require.Equal(t, refID, frame.RefID)
					}
				}
				require.Equal(t, "snapshots", response.Responses["A"].Frames[0].Name)
				require.Equal(t, "transitions", response.Responses["B"].Frames[0].Name)
				require.Equal(t, expectedARMCalls*batch, armCalls)
				require.Equal(t, int32(2*batch), healthCalls.Load())
			}
		})
	}
}

func TestBackendQueryRetriesFailedARMReadsWithinBatch(t *testing.T) {
	armCalls := 0
	info, client := testServices(func(req *http.Request) (*http.Response, error) {
		armCalls++
		if armCalls == 1 {
			return jsonResponse(503, `{"error":{"message":"Temporarily unavailable"}}`), nil
		}
		return armResponse(req)
	}, func(req *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
	})
	queries := []backend.DataQuery{testQuery(false), testQuery(false)}
	queries[1].RefID = "B"
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), queries, info, client, testAudience, false)
	require.NoError(t, err)
	require.ErrorContains(t, response.Responses["A"].Error, "Temporarily unavailable")
	require.Equal(t, backend.ErrorSourceDownstream, response.Responses["A"].ErrorSource)
	require.NoError(t, response.Responses["B"].Error)
	require.Equal(t, 4, armCalls)
}

func TestBackendQueryKeepsPartialAndAllEntityFailures(t *testing.T) {
	for _, history := range []bool{false, true} {
		for _, all := range []bool{false, true} {
			t.Run(fmt.Sprintf("history=%t/all=%t", history, all), func(t *testing.T) {
				info, client := testServices(func(req *http.Request) (*http.Response, error) {
					if strings.HasSuffix(req.URL.Path, "/entities") {
						return jsonResponse(200, `{"value":[{"id":"a","name":"healthy-entity","properties":{}},{"id":"b","name":"failed-entity","properties":{}}]}`), nil
					}
					return armResponse(req)
				}, func(req *http.Request) (*http.Response, error) {
					if all || strings.Contains(req.URL.Path, "failed-entity") {
						return jsonResponse(403, `{"error":{"code":"Forbidden","message":"Health read denied"}}`), nil
					}
					if history {
						return jsonResponse(200, `{"value":[{"previousState":"Unknown","newState":"Healthy","occurredAt":"2026-11-24T22:30:00Z"}]}`), nil
					}
					return jsonResponse(200, `{"entityName":"healthy-entity","healthState":"Healthy"}`), nil
				})
				response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(history)}, info, client, testAudience, false)
				require.NoError(t, err)
				result := response.Responses["A"]
				if history {
					require.Len(t, result.Frames, 3)
					transitions, failures := result.Frames[0], result.Frames[2]
					require.Equal(t, data.FieldTypeTime, transitions.Fields[0].Type())
					require.Equal(t, "errors", failures.Name)
					require.Equal(t, "A", failures.RefID)
					failedCount, eventCount := 1, 1
					if all {
						failedCount, eventCount = 2, 0
					}
					require.Equal(t, eventCount, transitions.Rows())
					require.Equal(t, failedCount, failures.Rows())
					for i := 0; i < transitions.Rows(); i++ {
						event := frameRecord(t, transitions, i)
						require.Equal(t, "healthy-entity", event["entityName"])
						require.Equal(t, "2026-11-24T22:30:00Z", event["occurredAt"])
						require.Equal(t, "Healthy", event["newState"])
					}
					failure := frameRecord(t, failures, failedCount-1)
					require.Equal(t, "failed-entity", failure["entityName"])
					require.Contains(t, failure["error"], "Health read denied")
					require.NotContains(t, failure, "occurredAt")
					require.NotContains(t, failure, "newState")
					for _, frame := range result.Frames {
						_, err := frame.MarshalArrow()
						require.NoError(t, err)
					}
				} else {
					require.Len(t, result.Frames, 2)
					failure := frameRecord(t, result.Frames[0], 1)
					require.Equal(t, "failed-entity", failure["entityName"])
					require.Contains(t, failure["error"], "Health read denied")
					require.Nil(t, failure["healthState"])
				}
				require.Len(t, result.Frames[0].Meta.Notices, 1)
				if all {
					require.ErrorContains(t, result.Error, "all 2")
					require.Equal(t, backend.ErrorSourceDownstream, result.ErrorSource)
				} else {
					require.NoError(t, result.Error)
				}
			})
		}
	}
}

func TestBackendQueryKeepsValidEntitiesWhenDefinitionsFail(t *testing.T) {
	for _, history := range []bool{false, true} {
		t.Run(fmt.Sprintf("history=%t", history), func(t *testing.T) {
			var healthCalls atomic.Int32
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case testModelID + "/entities":
					return jsonResponse(200, `{"value":[
						{"id":"a","name":"child-entity","properties":{}},
						{"id":"b","name":"missing-properties"},
						{"id":"c","name":"invalid-properties","properties":123},
						{"id":"d","name":"child-entity","properties":{}}
					]}`), nil
				case testModelID + "/relationships":
					return jsonResponse(200, `{"value":[
						{"id":"keep","name":"keep","properties":{"parentEntityName":"parent-entity","childEntityName":"child-entity"}},
						{"id":"omit","name":"omit","properties":{"parentEntityName":"child-entity","childEntityName":"missing-properties"}}
					]}`), nil
				}
				return armResponse(req)
			}, func(req *http.Request) (*http.Response, error) {
				healthCalls.Add(1)
				expectedPath := "/api/entities/child-entity"
				if history {
					expectedPath += "/transitions"
				}
				if req.URL.Path != expectedPath {
					return nil, fmt.Errorf("unexpected health read: %s", req.URL.Path)
				}
				if history {
					return jsonResponse(200, `{"value":[{"previousState":"Unknown","newState":"Healthy","occurredAt":"2026-11-24T22:30:00Z"}]}`), nil
				}
				return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
			})
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(history)}, info, client, testAudience, false)
			require.NoError(t, err)
			result := response.Responses["A"]
			require.NoError(t, result.Error)
			require.EqualValues(t, 1, healthCalls.Load())
			require.Equal(t, "a", frameRecord(t, result.Frames[0], 0)["entityId"])
			require.Len(t, result.Frames[0].Meta.Notices, 1)
			require.Equal(t, 1, result.Frames[1].Rows())
			require.Equal(t, "keep", frameRecord(t, result.Frames[1], 0)["relationshipId"])

			failures, offset := result.Frames[0], 1
			if history {
				require.Len(t, result.Frames, 3)
				require.Equal(t, 1, result.Frames[0].Rows())
				failures, offset = result.Frames[2], 0
				require.Equal(t, "errors", failures.Name)
			}
			require.Equal(t, offset+3, failures.Rows())
			for i, message := range []string{"malformed", "decode", "duplicate"} {
				row := frameRecord(t, failures, offset+i)
				require.Contains(t, row["error"], message)
				if !history {
					require.Nil(t, row["healthState"])
				}
			}
		})
	}
}

func TestBackendQueryReportsARMErrorsAndUnsafeEndpoints(t *testing.T) {
	for _, mode := range []string{"ARM error", "missing URL", "unsafe URL", "wrong model"} {
		t.Run(mode, func(t *testing.T) {
			var healthCalls atomic.Int32
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				switch {
				case mode == "ARM error":
					return jsonResponse(400, `{"error":{"code":"NoRegisteredProviderFound","message":"API version unavailable"}}`), nil
				case req.URL.Path == testModelID && (mode == "missing URL" || mode == "unsafe URL" || mode == "wrong model"):
					id, endpoint := testModelID, ""
					if mode == "unsafe URL" {
						endpoint = "https://attacker.test"
					} else if mode == "wrong model" {
						id, endpoint = testModelID+"-other", testEndpoint
					}
					return jsonResponse(200, fmt.Sprintf(`{"id":%q,"name":"model-1","properties":{"dataPlaneUri":%q}}`, id, endpoint)), nil
				}
				return armResponse(req)
			}, func(req *http.Request) (*http.Response, error) {
				healthCalls.Add(1)
				return nil, fmt.Errorf("unexpected health request")
			})
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(false)}, info, client, testAudience, false)
			require.NoError(t, err)
			result := response.Responses["A"]
			require.Error(t, result.Error)
			require.Empty(t, result.Frames)
			require.Zero(t, healthCalls.Load())
			switch mode {
			case "ARM error":
				require.ErrorContains(t, result.Error, "API version unavailable")
				require.Equal(t, backend.ErrorSourceDownstream, result.ErrorSource)
			case "wrong model":
				require.ErrorContains(t, result.Error, "missing its expected id or name")
				require.Equal(t, backend.ErrorSourceDownstream, result.ErrorSource)
			default:
				require.NotEqual(t, backend.ErrorSourceDownstream, result.ErrorSource)
			}
		})
	}
}

func TestBackendQueryCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	info, client := testServices(armResponse, func(req *http.Request) (*http.Response, error) {
		cancel()
		return nil, req.Context().Err()
	})
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(ctx, []backend.DataQuery{testQuery(false)}, info, client, testAudience, false)
	require.NoError(t, err)
	require.ErrorIs(t, response.Responses["A"].Error, context.Canceled)
	require.Equal(t, backend.ErrorSourceDownstream, response.Responses["A"].ErrorSource)
	require.Empty(t, response.Responses["A"].Frames)
}

func TestReadEntitiesRefillsAvailableSlots(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	entities := make([]entityDefinition, maxConcurrentReads+1)
	for i := range entities {
		entities[i].Name = fmt.Sprint(i)
	}
	started := make(chan string, len(entities))
	release := make(chan struct{}, len(entities))
	done := make(chan struct{})
	var active atomic.Int32
	var results []entityResult
	var err error
	go func() {
		defer close(done)
		results, err = readEntities(ctx, entities, func(name string) entityResult {
			if count := active.Add(1); count > maxConcurrentReads {
				t.Errorf("too many concurrent reads: %d", count)
			}
			defer active.Add(-1)
			started <- name
			select {
			case <-release:
			case <-ctx.Done():
			}
			return entityResult{EntityName: name}
		})
	}()
	defer func() { cancel(); <-done }()
	for range maxConcurrentReads {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("initial reads did not start")
		}
	}
	release <- struct{}{}
	select {
	case name := <-started:
		require.Equal(t, entities[maxConcurrentReads].Name, name)
	case <-ctx.Done():
		t.Fatal("next entity did not start when one slot became available")
	}
	for range entities {
		release <- struct{}{}
	}
	<-done
	require.NoError(t, err)
	for i, result := range results {
		require.Equal(t, entities[i].Name, result.EntityName)
	}
}

func TestBackendQueryPreservesErrorSources(t *testing.T) {
	for _, mode := range []string{"query", "model", "entity list", "entity", "snapshot", "transition list", "transition", "HTTP", "connection"} {
		t.Run(mode, func(t *testing.T) {
			query := testQuery(mode == "transition list" || mode == "transition")
			if mode == "query" {
				query.JSON = json.RawMessage(`{"azureHealthModels":`)
			}
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				switch {
				case mode == "model":
					return jsonResponse(200, `{"id":`), nil
				case mode == "entity list" && strings.HasSuffix(req.URL.Path, "/entities"):
					return jsonResponse(200, `{"value":{}}`), nil
				case mode == "entity" && strings.HasSuffix(req.URL.Path, "/entities"):
					return jsonResponse(200, `{"value":[{"name":123}]}`), nil
				case mode == "HTTP":
					return jsonResponse(403, `{"error":{"message":"Access denied"}}`), nil
				case mode == "connection":
					return nil, fmt.Errorf("connection failed")
				}
				return armResponse(req)
			}, func(req *http.Request) (*http.Response, error) {
				if mode == "transition" {
					return jsonResponse(200, `{"value":[{"previousState":"Healthy","newState":"Unhealthy","occurredAt":"invalid"}]}`), nil
				}
				return jsonResponse(200, `{"entityName":`), nil
			})
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{query}, info, client, testAudience, false)
			require.NoError(t, err)
			result := response.Responses["A"]
			require.Error(t, result.Error)
			expectedSource := backend.ErrorSourcePlugin
			if mode == "HTTP" || mode == "connection" {
				expectedSource = backend.ErrorSourceDownstream
			}
			require.Equal(t, expectedSource, result.ErrorSource)
			if expectedSource == backend.ErrorSourcePlugin {
				require.ErrorContains(t, result.Error, "decode Health Models")
			}
		})
	}
}

func TestBackendQueryMixedFailuresPreservePluginErrorSource(t *testing.T) {
	info, client := testServices(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/entities") {
			return jsonResponse(200, `{"value":[{"id":"a","name":"denied-entity","properties":{}},{"id":"b","name":"malformed-entity","properties":{}}]}`), nil
		}
		return armResponse(req)
	}, func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "denied-entity") {
			return jsonResponse(403, `{"error":{"message":"Access denied"}}`), nil
		}
		return jsonResponse(200, `{"entityName":`), nil
	})
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(false)}, info, client, testAudience, false)
	require.NoError(t, err)
	result := response.Responses["A"]
	require.ErrorContains(t, result.Error, "all 2")
	require.Equal(t, backend.ErrorSourcePlugin, result.ErrorSource)
	require.Len(t, result.Frames, 2)
	require.Contains(t, frameRecord(t, result.Frames[0], 0)["error"], "Access denied")
	require.Contains(t, frameRecord(t, result.Frames[0], 1)["error"], "decode Health Models response")
}

func TestBackendQueryEmptyHistoryAndMalformedHealth(t *testing.T) {
	for _, mode := range []string{"empty", "snapshot", "history", "missing state"} {
		t.Run(mode, func(t *testing.T) {
			info, client := testServices(armResponse, func(req *http.Request) (*http.Response, error) {
				body := `{"value":[]}`
				if mode == "snapshot" {
					body = `{"entityName":"wrong-entity","healthState":"Healthy"}`
				} else if mode == "history" {
					body = `{"value":[{"previousState":"Unknown","newState":"Healthy","occurredAt":"invalid"}]}`
				} else if mode == "missing state" {
					body = `{"value":[{"newState":"Healthy","occurredAt":"2026-11-24T22:30:00Z"}]}`
				}
				return jsonResponse(200, body), nil
			})
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(mode != "snapshot")}, info, client, testAudience, false)
			require.NoError(t, err)
			if mode == "empty" {
				require.NoError(t, response.Responses["A"].Error)
				require.Len(t, response.Responses["A"].Frames, 2)
				require.Zero(t, response.Responses["A"].Frames[0].Rows())
				require.Equal(t, data.FieldTypeTime, response.Responses["A"].Frames[0].Fields[0].Type())
			} else {
				require.Error(t, response.Responses["A"].Error)
				require.Equal(t, backend.ErrorSourcePlugin, response.Responses["A"].ErrorSource)
			}
		})
	}
}

func TestBackendQueryHistoryFlattensAndSortsTransitions(t *testing.T) {
	info, client := testServices(func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/entities"):
			if req.URL.Query().Get("page") == "2" {
				return jsonResponse(200, `{"value":[{"id":"b","name":"second-entity","properties":{}}]}`), nil
			}
			return jsonResponse(200, `{"value":[{"id":"a","name":"first-entity","properties":{"displayName":"First"}}],"nextLink":"?page=2"}`), nil
		default:
			return armResponse(req)
		}
	}, func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "first-entity") {
			if req.URL.Query().Get("page") == "2" {
				return jsonResponse(200, `{"value":[{"previousState":"Unknown","newState":"Healthy","occurredAt":"2026-11-24T23:10:00.1234567+01:00"}]}`), nil
			}
			return jsonResponse(200, `{"value":[{"previousState":"Healthy","newState":"Degraded","occurredAt":"2026-11-24T22:50:00Z"}],"nextLink":"?page=2"}`), nil
		}
		return jsonResponse(200, `{"value":[{"previousState":"Unknown","newState":"Unhealthy","occurredAt":"2026-11-24T22:30:00Z"}]}`), nil
	})
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(true)}, info, client, testAudience, false)
	require.NoError(t, err)
	result := response.Responses["A"]
	require.NoError(t, result.Error)
	require.Len(t, result.Frames, 2)
	frame := result.Frames[0]
	_, err = frame.MarshalArrow()
	require.NoError(t, err)
	for i := 0; i < frame.Rows(); i++ {
		require.NotContains(t, frameRecord(t, frame, i), "error")
	}
	require.Equal(t, 3, frame.Rows())
	require.Equal(t, map[string]any{"occurredAt": "2026-11-24T22:10:00.1234567Z", "entityId": "a", "entityName": "first-entity", "displayName": "First", "previousState": "Unknown", "newState": "Healthy"}, frameRecord(t, frame, 0))
	require.Equal(t, "second-entity", frameRecord(t, frame, 1)["entityName"])
	require.Equal(t, "Unhealthy", frameRecord(t, frame, 1)["newState"])
	require.Equal(t, "Degraded", frameRecord(t, frame, 2)["newState"])
}

func TestBackendQueryEmptyEntitiesKeepsTypedSchema(t *testing.T) {
	for _, history := range []bool{false, true} {
		t.Run(fmt.Sprint(history), func(t *testing.T) {
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/entities") {
					return jsonResponse(200, `{"value":[]}`), nil
				}
				return armResponse(req)
			}, func(req *http.Request) (*http.Response, error) {
				return nil, fmt.Errorf("unexpected health request for empty entity list")
			})
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(history)}, info, client, testAudience, false)
			require.NoError(t, err)
			result := response.Responses["A"]
			require.NoError(t, result.Error)
			require.Len(t, result.Frames, 2)
			require.Equal(t, "relationships", result.Frames[1].Name)
			for _, field := range result.Frames[1].Fields {
				require.Equal(t, data.FieldTypeString, field.Type())
			}
			for _, frame := range result.Frames {
				_, err := frame.MarshalArrow()
				require.NoError(t, err)
				require.Zero(t, frame.Rows())
				require.NotEmpty(t, frame.Fields)
			}
		})
	}
}

func TestBackendQueryReturnsPaginatedRelationships(t *testing.T) {
	for _, history := range []bool{false, true} {
		t.Run(fmt.Sprint(history), func(t *testing.T) {
			relationshipCalls := 0
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/relationships") {
					relationshipCalls++
					if req.URL.Query().Get("page") == "2" {
						return jsonResponse(200, `{"value":[{"id":"relationship-b","name":"second-link","properties":{"parentEntityName":"parent-entity","childEntityName":"child-entity"}}]}`), nil
					}
					require.Equal(t, ARMApiVersion, req.URL.Query().Get("api-version"))
					require.Equal(t, "2026-11-24T23:00:00Z", req.URL.Query().Get("timestamp"))
					return jsonResponse(200, `{"value":[{"id":"relationship-a","name":"first-link","properties":{"parentEntityName":"root-entity","childEntityName":"parent-entity"}}],"nextLink":"?page=2"}`), nil
				}
				return armResponse(req)
			}, func(req *http.Request) (*http.Response, error) {
				if history {
					return jsonResponse(200, `{"value":[]}`), nil
				}
				return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
			})
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(history)}, info, client, testAudience, false)
			require.NoError(t, err)
			result := response.Responses["A"]
			require.NoError(t, result.Error)
			require.Equal(t, 2, relationshipCalls)
			require.Len(t, result.Frames, 2)
			frame := result.Frames[1]
			require.Equal(t, "relationships", frame.Name)
			require.Equal(t, "A", frame.RefID)
			require.Equal(t, 2, frame.Rows())
			require.Equal(t, map[string]any{
				"relationshipId": "relationship-a", "relationshipName": "first-link",
				"parentEntityName": "root-entity", "childEntityName": "parent-entity",
			}, frameRecord(t, frame, 0))
			require.Equal(t, map[string]any{
				"relationshipId": "relationship-b", "relationshipName": "second-link",
				"parentEntityName": "parent-entity", "childEntityName": "child-entity",
			}, frameRecord(t, frame, 1))
			for _, field := range frame.Fields {
				require.Equal(t, data.FieldTypeString, field.Type())
			}
			_, err = frame.MarshalArrow()
			require.NoError(t, err)
		})
	}
}

func TestBackendQueryReportsRelationshipFailures(t *testing.T) {
	for _, mode := range []string{"HTTP", "decode", "missing parent", "missing child", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/relationships") {
					switch mode {
					case "HTTP":
						return jsonResponse(403, `{"error":{"message":"Relationships denied"}}`), nil
					case "decode":
						return jsonResponse(200, `{"value":[{"properties":{"parentEntityName":123}}]}`), nil
					case "missing parent":
						return jsonResponse(200, `{"value":[{"id":"link","name":"link","properties":{"childEntityName":"child-entity"}}]}`), nil
					case "duplicate":
						return jsonResponse(200, `{"value":[
							{"id":"link","name":"link","properties":{"parentEntityName":"root-entity","childEntityName":"child-entity"}},
							{"id":"LINK","name":"LINK","properties":{"parentEntityName":"root-entity","childEntityName":"child-entity"}}
						]}`), nil
					default:
						return jsonResponse(200, `{"value":[{"id":"link","name":"link","properties":{"parentEntityName":"root-entity"}}]}`), nil
					}
				}
				return armResponse(req)
			}, func(req *http.Request) (*http.Response, error) {
				t.Error("health reads must not run after a relationship failure")
				return nil, fmt.Errorf("unexpected health read")
			})
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(false)}, info, client, testAudience, false)
			require.NoError(t, err)
			result := response.Responses["A"]
			require.Error(t, result.Error)
			require.Empty(t, result.Frames)
			switch mode {
			case "decode":
				require.Equal(t, backend.ErrorSourcePlugin, result.ErrorSource)
				require.ErrorContains(t, result.Error, "decode Health Models relationship")
			case "HTTP":
				require.Equal(t, backend.ErrorSourceDownstream, result.ErrorSource)
				require.ErrorContains(t, result.Error, "Relationships denied")
			case "duplicate":
				require.Equal(t, backend.ErrorSourceDownstream, result.ErrorSource)
				require.ErrorContains(t, result.Error, `duplicate Health Models relationship name "LINK"`)
			default:
				require.ErrorContains(t, result.Error, "malformed relationship")
				require.Equal(t, backend.ErrorSourceDownstream, result.ErrorSource)
			}
		})
	}
}

func TestBackendQueryRejectsInvalidQueriesBeforeARMReads(t *testing.T) {
	for _, mode := range []string{"missing model", "invalid model ID", "relative path", "wrong subscription", "unknown type", "invalid range", "missing history start", "missing snapshot end", "missing clients", "invalid ARM URL"} {
		t.Run(mode, func(t *testing.T) {
			query := testQuery(true)
			switch mode {
			case "missing model":
				query.JSON = json.RawMessage(`{"azureHealthModels":{}}`)
			case "invalid model ID":
				query.JSON = json.RawMessage(strings.Replace(string(query.JSON), testModelID, "model-1", 1))
			case "relative path":
				query.JSON = json.RawMessage(strings.Replace(string(query.JSON), "model-1", "..", 1))
			case "wrong subscription":
				query.JSON = json.RawMessage(strings.Replace(string(query.JSON), `"subscription":"sub-a"`, `"subscription":"sub-b"`, 1))
			case "unknown type":
				query.JSON = json.RawMessage(strings.Replace(string(query.JSON), "Entity Health History", "invalid", 1))
			case "invalid range":
				query.TimeRange.From = query.TimeRange.To
			case "missing history start":
				query.TimeRange.From = time.Time{}
			case "missing snapshot end":
				query = testQuery(false)
				query.TimeRange.To = time.Time{}
			}
			calls := 0
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				calls++
				return armResponse(req)
			}, nil)
			if mode == "missing clients" {
				info.Services = nil
			} else if mode == "invalid ARM URL" {
				arm := info.Services[types.RouteAzureMonitor]
				arm.URL = "http://management.azure.com"
				info.Services[types.RouteAzureMonitor] = arm
			}
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{query}, info, client, testAudience, false)
			require.NoError(t, err)
			require.Error(t, response.Responses["A"].Error)
			require.Equal(t, backend.ErrorSourceDownstream, response.Responses["A"].ErrorSource)
			require.Zero(t, calls)
		})
	}
}

func TestBackendQueryDoesNotFollowRedirects(t *testing.T) {
	calls := 0
	info, client := testServices(func(req *http.Request) (*http.Response, error) {
		calls++
		response := jsonResponse(http.StatusFound, `{"error":{"message":"Redirect not allowed"}}`)
		response.Header.Set("Location", "https://attacker.test")
		return response, nil
	}, nil)
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(false)}, info, client, testAudience, false)
	require.NoError(t, err)
	require.ErrorContains(t, response.Responses["A"].Error, "Redirect not allowed")
	require.Equal(t, 1, calls)
	require.Nil(t, info.Services[types.RouteAzureMonitor].HTTPClient.CheckRedirect)
}
