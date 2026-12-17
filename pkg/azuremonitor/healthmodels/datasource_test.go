package healthmodels

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/kinds/dataquery"
	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/types"
)

const testModelID = "/subscriptions/sub-a/resourceGroups/rg/providers/Microsoft.CloudHealth/healthmodels/model-1"

func testQuery(history bool) backend.DataQuery {
	queryType := dataquery.AzureHealthModelsQueryTypeEntityHealthSnapshot
	if history {
		queryType = dataquery.AzureHealthModelsQueryTypeEntityHealthHistory
	}
	return backend.DataQuery{RefID: "A", QueryType: types.RouteAzureHealthModels,
		JSON:      json.RawMessage(fmt.Sprintf(`{"subscription":"sub-a","azureHealthModels":{"healthModelResourceId":%q,"dataPlaneUri":%q,"queryType":%q}}`, testModelID, testEndpoint, queryType)),
		TimeRange: backend.TimeRange{From: time.Date(2026, 11, 24, 22, 0, 0, 0, time.UTC), To: time.Date(2026, 11, 24, 23, 0, 0, 0, time.UTC)}}
}

func armResponse(req *http.Request) (*http.Response, error) {
	switch req.URL.Path {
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

func TestSelectEntitySubtree(t *testing.T) {
	root := testFrameEntity("root-entity", "Root")
	first := testFrameEntity("first-child", "First")
	second := testFrameEntity("second-child", "Second")
	shared := testFrameEntity("shared-child", "Shared")
	outside := testFrameEntity("outside-entity", "Outside")
	loadError := backend.PluginError(fmt.Errorf("entity definition could not be decoded"))
	outside.loadError = loadError
	failedRoot, failedChild := root, first
	failedRoot.loadError, failedChild.loadError = loadError, loadError

	secondToShared := testFrameRelationship("second-shared", second.Name, shared.Name)
	outsideToShared := testFrameRelationship("outside-shared", outside.Name, shared.Name)
	rootToFirst := testFrameRelationship("root-first", root.Name, first.Name)
	firstToShared := testFrameRelationship("first-shared", first.Name, shared.Name)
	rootToSecond := testFrameRelationship("root-second", root.Name, second.Name)
	cycle := testFrameRelationship("first-root", first.Name, root.Name)
	entities := []entityDefinition{outside, shared, second, root, first}
	relationships := []relationshipDefinition{secondToShared, outsideToShared, rootToFirst, firstToShared, rootToSecond}

	for _, tt := range []struct {
		name              string
		root              string
		entities          []entityDefinition
		relationships     []relationshipDefinition
		wantEntities      []entityDefinition
		wantRelationships []relationshipDefinition
		wantError         error
	}{
		{
			name:              "no selection keeps the whole model",
			entities:          entities,
			relationships:     relationships,
			wantEntities:      entities,
			wantRelationships: relationships,
		},
		{
			name:              "shared child keeps selected parents and excludes outside parents",
			root:              root.Name,
			entities:          entities,
			relationships:     relationships,
			wantEntities:      []entityDefinition{root, first, second, shared},
			wantRelationships: []relationshipDefinition{secondToShared, rootToFirst, firstToShared, rootToSecond},
		},
		{
			name:              "cycle does not duplicate entities",
			root:              root.Name,
			entities:          []entityDefinition{root, first},
			relationships:     []relationshipDefinition{rootToFirst, cycle},
			wantEntities:      []entityDefinition{root, first},
			wantRelationships: []relationshipDefinition{rootToFirst, cycle},
		},
		{
			name:          "leaf excludes its parent",
			root:          first.Name,
			entities:      []entityDefinition{root, first},
			relationships: []relationshipDefinition{rootToFirst},
			wantEntities:  []entityDefinition{first},
		},
		{
			name:          "missing root returns no data",
			root:          root.Name,
			entities:      []entityDefinition{first, second, shared},
			relationships: relationships,
		},
		{
			name:              "missing descendant branch is skipped",
			root:              root.Name,
			entities:          []entityDefinition{root, second, shared},
			relationships:     []relationshipDefinition{rootToFirst, firstToShared, rootToSecond},
			wantEntities:      []entityDefinition{root, second},
			wantRelationships: []relationshipDefinition{rootToSecond},
		},
		{
			name:      "root load error is preserved",
			root:      root.Name,
			entities:  []entityDefinition{failedRoot},
			wantError: loadError,
		},
		{
			name:          "descendant load error is preserved",
			root:          root.Name,
			entities:      []entityDefinition{root, failedChild},
			relationships: []relationshipDefinition{rootToFirst},
			wantError:     loadError,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			resources := queryResources{
				client:        &http.Client{Timeout: time.Second},
				entities:      slices.Clone(tt.entities),
				relationships: slices.Clone(tt.relationships),
			}
			original := resources
			original.entities = slices.Clone(resources.entities)
			original.relationships = slices.Clone(resources.relationships)

			selected, err := resources.selectEntitySubtree(tt.root)

			require.Equal(t, original, resources)
			if tt.wantError != nil {
				require.ErrorIs(t, err, tt.wantError)
				require.Nil(t, selected)
				return
			}
			require.NoError(t, err)
			want := original
			want.entities = tt.wantEntities
			want.relationships = tt.wantRelationships
			require.Equal(t, &want, selected)
		})
	}
}

func TestBackendQueryUsesSavedEndpointAndBuildsFrames(t *testing.T) {
	for _, history := range []bool{false, true} {
		for _, fromAlert := range []bool{false, true} {
			t.Run(fmt.Sprintf("history=%t/fromAlert=%t", history, fromAlert), func(t *testing.T) {
				query := testQuery(history)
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
					if strings.HasSuffix(req.URL.Path, "/transitions") {
						return jsonResponse(200, `{"value":[{"previousState":"Unknown","newState":"Healthy","occurredAt":"2026-11-23T00:00:00Z","reason":"keep"}]}`), nil
					}
					return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy","signalInputs":[]}`), nil
				})
				response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{query}, info, client, testAudience, fromAlert)
				require.NoError(t, err)
				result := response.Responses["A"]
				require.NoError(t, result.Error)
				require.Equal(t, 2, armCalls)
				if history {
					require.Len(t, result.Frames, 1)
				} else {
					require.Len(t, result.Frames, 2)
				}
				for _, frame := range result.Frames {
					require.Equal(t, query.RefID, frame.RefID)
					_, err := frame.MarshalArrow()
					require.NoError(t, err)
					for _, field := range frame.Fields {
						require.False(t, field.Type().JSON())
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
				if history {
					require.Equal(t, "child-entity", frame.Name)
					require.Equal(t, data.VisTypeGraph, frame.Meta.PreferredVisualization)
					require.Equal(t, "state-timeline", frame.Meta.PreferredVisualizationPluginID)
					require.Equal(t, "/api/entities/child-entity/transitions", entityRequest.URL.Path)
					require.Equal(t, "2026-11-24T22:00:00Z", entityRequest.URL.Query().Get("startAt"))
					require.Equal(t, "2026-11-24T23:00:00Z", entityRequest.URL.Query().Get("endAt"))
					require.Empty(t, entityRequest.URL.Query().Get("timestamp"))
					require.Equal(t, "2026-11-24T22:00:00Z", record["time"])
					require.Equal(t, float64(0), record["healthState"])
					require.Equal(t, 2, frame.Rows())
					require.Equal(t, data.FieldTypeTime, frame.Fields[0].Type())
				} else {
					require.Equal(t, "nodes", frame.Name)
					require.Equal(t, data.VisType(data.VisTypeNodeGraph), frame.Meta.PreferredVisualization)
					require.Equal(t, "/api/entities/child-entity", entityRequest.URL.Path)
					require.Equal(t, "2026-11-24T23:00:00Z", entityRequest.URL.Query().Get("timestamp"))
					require.Empty(t, entityRequest.URL.Query().Get("startAt"))
					require.Empty(t, entityRequest.URL.Query().Get("endAt"))
					require.Equal(t, "child-entity", record["id"])
					require.Equal(t, "Child", record["title"])
					require.Equal(t, "", record["subtitle"])
					require.Equal(t, "Healthy", record["mainstat"])
					require.Equal(t, float64(1), record["arc__healthy"])
					require.Equal(t, "2026-11-24T23:00:00Z", record["detail__snapshotTime"])
				}
			})
		}
	}
}

func TestBackendQueryDefaultsModelOnlyQueryToSnapshot(t *testing.T) {
	query := testQuery(false)
	query.JSON = json.RawMessage(fmt.Sprintf(`{"azureHealthModels":{"healthModelResourceId":%q,"dataPlaneUri":%q}}`, testModelID, testEndpoint))
	info, client := testServices(armResponse, func(req *http.Request) (*http.Response, error) {
		require.NotContains(t, req.URL.Path, "/transitions")
		require.Equal(t, "2026-11-24T23:00:00Z", req.URL.Query().Get("timestamp"))
		return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
	})
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{query}, info, client, testAudience, false)
	require.NoError(t, err)
	result := response.Responses[query.RefID]
	require.NoError(t, result.Error)
	require.Len(t, result.Frames, 2)
	require.Equal(t, "nodes", result.Frames[0].Name)
	require.Equal(t, query.RefID, result.Frames[0].RefID)
	require.Equal(t, "Healthy", frameRecord(t, result.Frames[0], 0)["mainstat"])
}

func TestBackendQueryRejectsUnsafeSavedEndpoint(t *testing.T) {
	armCalls := 0
	var healthCalls atomic.Int32
	info, client := testServices(func(req *http.Request) (*http.Response, error) {
		armCalls++
		return armResponse(req)
	}, func(req *http.Request) (*http.Response, error) {
		healthCalls.Add(1)
		return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
	})
	query := testQuery(false)
	query.JSON = json.RawMessage(strings.Replace(string(query.JSON), testEndpoint, "https://attacker.test", 1))
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{query}, info, client, testAudience, false)
	require.NoError(t, err)
	require.ErrorContains(t, response.Responses["A"].Error, "outside the configured Cloud Health environment")
	require.Equal(t, backend.ErrorSourceDownstream, response.Responses["A"].ErrorSource)
	require.Empty(t, response.Responses["A"].Frames)
	require.Zero(t, armCalls)
	require.Zero(t, healthCalls.Load())
}

func TestBackendQuerySharesARMResourcesWithinBatch(t *testing.T) {
	for _, mode := range []string{"same model and time", "same time in another zone", "different model", "different time"} {
		t.Run(mode, func(t *testing.T) {
			queries := []backend.DataQuery{testQuery(false), testQuery(true)}
			queries[1].RefID = "B"
			expectedARMCalls := 2
			switch mode {
			case "same time in another zone":
				queries[1].TimeRange.To = queries[1].TimeRange.To.In(time.FixedZone("offset", 3600))
			case "different model":
				queries[1].JSON = json.RawMessage(strings.Replace(string(queries[1].JSON), "model-1", "model-2", 1))
				expectedARMCalls = 4
			case "different time":
				queries[1].TimeRange.To = queries[1].TimeRange.To.Add(time.Minute)
				expectedARMCalls = 4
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
				return nil, fmt.Errorf("unexpected ARM operation: %s", req.URL)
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
					if refID == "B" {
						require.Len(t, result.Frames, 1)
					} else {
						require.Len(t, result.Frames, 2)
					}
					for _, frame := range result.Frames {
						require.Equal(t, refID, frame.RefID)
					}
				}
				require.Equal(t, "nodes", response.Responses["A"].Frames[0].Name)
				require.Equal(t, "child-entity", response.Responses["B"].Frames[0].Name)
				require.Equal(t, expectedARMCalls*batch, armCalls)
				require.Equal(t, int32(3*batch), healthCalls.Load())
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
	require.Equal(t, 3, armCalls)
}

func TestBackendQueryRetriesFailedRelationshipReadsWithinBatch(t *testing.T) {
	armCalls := 0
	relationshipCalls := 0
	info, client := testServices(func(req *http.Request) (*http.Response, error) {
		armCalls++
		if strings.HasSuffix(req.URL.Path, "/relationships") {
			relationshipCalls++
			if relationshipCalls == 1 {
				return jsonResponse(503, `{"error":{"message":"Relationships temporarily unavailable"}}`), nil
			}
		}
		return armResponse(req)
	}, func(req *http.Request) (*http.Response, error) {
		return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
	})
	queries := []backend.DataQuery{testQuery(false), testQuery(false)}
	queries[1].RefID = "B"
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), queries, info, client, testAudience, false)
	require.NoError(t, err)
	require.ErrorContains(t, response.Responses["A"].Error, "Relationships temporarily unavailable")
	require.Equal(t, backend.ErrorSourceDownstream, response.Responses["A"].ErrorSource)
	require.Empty(t, response.Responses["A"].Frames)
	require.NoError(t, response.Responses["B"].Error)
	require.Len(t, response.Responses["B"].Frames, 2)
	require.Equal(t, 2, relationshipCalls)
	require.Equal(t, 4, armCalls)
}

func TestBackendQueryReturnsPartialEntityHealth(t *testing.T) {
	for _, test := range []struct {
		name      string
		history   bool
		all       bool
		metadata  bool
		protocol  bool
		status    int
		fromAlert bool
		wantError string
	}{
		{name: "partial snapshot", status: http.StatusForbidden},
		{name: "all snapshots fail", all: true, status: http.StatusForbidden, wantError: "snapshot failed for 3 of 3 entities"},
		{name: "partial history throttled", history: true, status: http.StatusTooManyRequests},
		{name: "partial history unavailable in alerts", history: true, status: http.StatusServiceUnavailable, fromAlert: true},
		{name: "all histories fail", history: true, all: true, status: http.StatusForbidden, wantError: "history failed for 3 of 3 entities"},
		{name: "snapshot enrichment fails", history: true, metadata: true, status: http.StatusForbidden},
		{name: "invalid history response", history: true, protocol: true, wantError: "must contain a value array"},
	} {
		t.Run(test.name, func(t *testing.T) {
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/entities") {
					return jsonResponse(200, `{"value":[
						{"id":"a","name":"healthy-entity","properties":{"displayName":"Service"}},
						{"id":"b","name":"unknown-entity","properties":{"displayName":"Service"}},
						{"id":"c","name":"failed-entity","properties":{"displayName":"Service"}}
					]}`), nil
				}
				if strings.HasSuffix(req.URL.Path, "/relationships") {
					return jsonResponse(200, `{"value":[
						{"id":"first-link","name":"first-link","properties":{"parentEntityName":"healthy-entity","childEntityName":"failed-entity"}},
						{"id":"second-link","name":"second-link","properties":{"parentEntityName":"unknown-entity","childEntityName":"failed-entity"}}
					]}`), nil
				}
				return armResponse(req)
			}, func(req *http.Request) (*http.Response, error) {
				history := strings.HasSuffix(req.URL.Path, "/transitions")
				name := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, "/api/entities/"), "/transitions")
				failed := history == test.history && (test.all || name == "failed-entity")
				if test.metadata {
					failed = !history
				}
				if failed {
					if test.protocol {
						return jsonResponse(200, `{}`), nil
					}
					return jsonResponse(test.status, `{"error":{"message":"Health read denied"}}`), nil
				}
				state := "Healthy"
				if name == "unknown-entity" {
					state = "Unknown"
				}
				if history {
					return jsonResponse(200, fmt.Sprintf(`{"value":[{"previousState":"Unknown","newState":%q,"occurredAt":"2026-11-24T22:30:00Z"}]}`, state)), nil
				}
				return jsonResponse(200, fmt.Sprintf(`{"entityName":%q,"healthState":%q}`, name, state)), nil
			})
			query := testQuery(test.history)
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{query}, info, client, testAudience, test.fromAlert)
			require.NoError(t, err)
			result := response.Responses["A"]
			if test.wantError != "" {
				require.ErrorContains(t, result.Error, test.wantError)
				require.Equal(t, backend.ErrorSourceDownstream, result.ErrorSource)
				require.Empty(t, result.Frames)
				return
			}

			if test.history {
				require.Error(t, result.Error)
				require.Equal(t, backend.ErrorSourceDownstream, result.ErrorSource)
				require.Len(t, result.Frames, 3)
				require.Equal(t, "healthy-entity", result.Frames[0].Name)
				require.Equal(t, "unknown-entity", result.Frames[1].Name)
				require.Equal(t, float64(healthy), frameRecord(t, result.Frames[0], 2)["healthState"])
				require.Equal(t, float64(unknown), frameRecord(t, result.Frames[1], 2)["healthState"])
				failed := result.Frames[2]
				require.Equal(t, "failed-entity", failed.Name)
				require.Equal(t, "Service (failed-entity)", failed.Fields[1].Config.DisplayNameFromDS)
				require.Equal(t, data.FieldTypeNullableInt32, failed.Fields[1].Type())
				if test.metadata {
					require.Equal(t, float64(healthy), frameRecord(t, failed, 2)["healthState"])
				} else {
					require.Equal(t, 2, failed.Rows())
					require.Equal(t, query.TimeRange.From, failed.Fields[0].At(0))
					require.Equal(t, query.TimeRange.To, failed.Fields[0].At(1))
					for row := 0; row < failed.Rows(); row++ {
						require.Nil(t, failed.Fields[1].At(row))
					}
				}
			} else {
				require.NoError(t, result.Error)
				require.Len(t, result.Frames, 2)
				nodes, edges := result.Frames[0], result.Frames[1]
				require.Equal(t, 3, nodes.Rows())
				require.Equal(t, "Healthy", frameRecord(t, nodes, 0)["mainstat"])
				require.Equal(t, "Unknown", frameRecord(t, nodes, 1)["mainstat"])
				require.Equal(t, float64(1), frameRecord(t, nodes, 1)["arc__unknown"])
				failed := frameRecord(t, nodes, 2)
				require.Equal(t, "failed-entity", failed["id"])
				require.Equal(t, "", failed["mainstat"])
				for _, arc := range []string{"arc__healthy", "arc__degraded", "arc__unhealthy", "arc__unknown"} {
					require.Equal(t, float64(0), failed[arc])
				}
				require.Equal(t, []map[string]any{
					{"id": "first-link", "source": "healthy-entity", "target": "failed-entity"},
					{"id": "second-link", "source": "unknown-entity", "target": "failed-entity"},
				}, frameRecords(t, edges))
			}
			require.Len(t, result.Frames[0].Meta.Notices, 2)
			notice := result.Frames[0].Meta.Notices[1]
			require.Equal(t, data.NoticeSeverityError, notice.Severity)
			require.Contains(t, notice.Text, "failed-entity")
			require.Contains(t, notice.Text, "Health read denied")
			if test.history {
				require.ErrorContains(t, result.Error, notice.Text)
			}
			switch {
			case test.metadata:
				require.Contains(t, notice.Text, "snapshot failed for 3 of 3 entities")
			case test.history:
				require.Contains(t, notice.Text, "history failed for 1 of 3 entities")
				require.NotContains(t, notice.Text, "snapshot failed")
			default:
				require.Contains(t, notice.Text, "snapshot failed for 1 of 3 entities")
			}
			for _, frame := range result.Frames[1:] {
				require.Empty(t, frame.Meta.Notices)
			}
		})
	}
}

func TestBackendQueryReportsDefinitionFailuresWithoutIncompleteFrames(t *testing.T) {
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
				if req.URL.Path != "/api/entities/child-entity" {
					return nil, fmt.Errorf("unexpected health read: %s", req.URL.Path)
				}
				return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
			})
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(history)}, info, client, testAudience, false)
			require.NoError(t, err)
			result := response.Responses["A"]
			require.ErrorContains(t, result.Error, "snapshot failed for 3 of 4 entities")
			require.Equal(t, backend.ErrorSourcePlugin, result.ErrorSource)
			require.Empty(t, result.Frames)
			require.EqualValues(t, 1, healthCalls.Load())
			for _, message := range []string{"malformed", "decode", "duplicate"} {
				require.ErrorContains(t, result.Error, message)
			}
		})
	}
}

func TestBackendQueryReportsARMErrors(t *testing.T) {
	var healthCalls atomic.Int32
	info, client := testServices(func(req *http.Request) (*http.Response, error) {
		return jsonResponse(400, `{"error":{"code":"NoRegisteredProviderFound","message":"API version unavailable"}}`), nil
	}, func(req *http.Request) (*http.Response, error) {
		healthCalls.Add(1)
		return nil, fmt.Errorf("unexpected health request")
	})
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(false)}, info, client, testAudience, false)
	require.NoError(t, err)
	result := response.Responses["A"]
	require.ErrorContains(t, result.Error, "API version unavailable")
	require.Equal(t, backend.ErrorSourceDownstream, result.ErrorSource)
	require.Empty(t, result.Frames)
	require.Zero(t, healthCalls.Load())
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
	for _, mode := range []string{"query", "entity list", "entity", "snapshot", "transition list", "transition", "HTTP", "connection"} {
		t.Run(mode, func(t *testing.T) {
			query := testQuery(mode == "transition list" || mode == "transition")
			if mode == "query" {
				query.JSON = json.RawMessage(`{"azureHealthModels":`)
			}
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				switch {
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
				if (mode == "transition" || mode == "transition list") && !strings.HasSuffix(req.URL.Path, "/transitions") {
					return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
				}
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
	require.ErrorContains(t, result.Error, "failed for 2 of 2 entities")
	require.Equal(t, backend.ErrorSourcePlugin, result.ErrorSource)
	require.ErrorContains(t, result.Error, "Access denied")
	require.Empty(t, result.Frames)
}

func TestEntityResultsErrorBoundsFailureDetails(t *testing.T) {
	for _, test := range []struct {
		name       string
		count      int
		nameSuffix string
		message    string
	}{
		{name: "many errors", count: 10000, message: strings.Repeat("x", 1024)},
		{name: "multibyte names and messages", count: 4, nameSuffix: strings.Repeat("\u754c", 512), message: strings.Repeat("\u932f", 1024)},
	} {
		t.Run(test.name, func(t *testing.T) {
			results := make([]entityResult, test.count)
			for i := range results {
				results[i] = entityResult{
					EntityName:  fmt.Sprintf("entity-%05d%s", i, test.nameSuffix),
					Error:       test.message,
					ErrorSource: backend.ErrorSourceDownstream,
				}
			}
			results[len(results)-1].ErrorSource = backend.ErrorSourcePlugin

			err := entityResultsError("snapshot", results)
			require.ErrorContains(t, err, fmt.Sprintf("failed for %d of %d entities", test.count, test.count))
			require.ErrorContains(t, err, "entity-00000")
			require.ErrorContains(t, err, "entity-00002")
			require.NotContains(t, err.Error(), "entity-00003")
			require.ErrorContains(t, err, fmt.Sprintf("%d additional entity errors omitted", test.count-3))
			require.ErrorContains(t, err, "...")
			require.LessOrEqual(t, len(err.Error()), 4*1024)
			require.True(t, utf8.ValidString(err.Error()))
			require.Equal(t, backend.ErrorSourcePlugin, backend.ErrorResponseWithErrorSource(err).ErrorSource)
		})
	}
}

func TestBackendQueryEmptyHistoryAndMalformedHealth(t *testing.T) {
	for _, mode := range []string{"empty", "snapshot", "history", "missing state"} {
		t.Run(mode, func(t *testing.T) {
			info, client := testServices(armResponse, func(req *http.Request) (*http.Response, error) {
				body := `{"entityName":"child-entity","healthState":"Healthy"}`
				if strings.HasSuffix(req.URL.Path, "/transitions") {
					body = `{"value":[]}`
				}
				switch {
				case mode == "snapshot":
					body = `{"entityName":"wrong-entity","healthState":"Healthy"}`
				case mode == "history" && strings.HasSuffix(req.URL.Path, "/transitions"):
					body = `{"value":[{"previousState":"Unknown","newState":"Healthy","occurredAt":"invalid"}]}`
				case mode == "missing state":
					body = `{"value":[{"newState":"Healthy","occurredAt":"2026-11-24T22:30:00Z"}]}`
				}
				return jsonResponse(200, body), nil
			})
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(mode != "snapshot")}, info, client, testAudience, false)
			require.NoError(t, err)
			if mode == "empty" {
				require.NoError(t, response.Responses["A"].Error)
				require.Len(t, response.Responses["A"].Frames, 1)
				require.Equal(t, 2, response.Responses["A"].Frames[0].Rows())
				require.Equal(t, data.FieldTypeTime, response.Responses["A"].Frames[0].Fields[0].Type())
			} else {
				require.Error(t, response.Responses["A"].Error)
				require.Equal(t, backend.ErrorSourcePlugin, response.Responses["A"].ErrorSource)
			}
		})
	}
}

func TestBackendQueryHistoryUsesPaginatedEntitiesAndTransitions(t *testing.T) {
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
		if !strings.HasSuffix(req.URL.Path, "/transitions") {
			name := strings.TrimPrefix(req.URL.Path, "/api/entities/")
			state := "Unhealthy"
			if name == "first-entity" {
				state = "Degraded"
			}
			return jsonResponse(200, fmt.Sprintf(`{"entityName":%q,"healthState":%q}`, name, state)), nil
		}
		if strings.Contains(req.URL.Path, "first-entity") {
			if req.URL.Query().Get("page") == "2" {
				return jsonResponse(200, `{"value":[
					{"previousState":"Unhealthy","newState":"Healthy","occurredAt":"2026-11-24T22:50:00Z"},
					{"previousState":"Unknown","newState":"Unhealthy","occurredAt":"2026-11-24T23:10:00.1234567+01:00"}
				]}`), nil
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
	require.Equal(t, "first-entity", frame.Name)
	require.Equal(t, 4, frame.Rows())
	require.Equal(t, map[string]any{"time": "2026-11-24T22:10:00.1234567Z", "healthState": float64(2)}, frameRecord(t, frame, 1))
	require.Equal(t, float64(degraded), frameRecord(t, frame, 2)["healthState"])
	require.Equal(t, float64(degraded), frameRecord(t, frame, 3)["healthState"])
	require.Equal(t, "second-entity", result.Frames[1].Name)
	require.Equal(t, 3, result.Frames[1].Rows())
	require.Equal(t, float64(unhealthy), frameRecord(t, result.Frames[1], 1)["healthState"])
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
			if history {
				require.Empty(t, result.Frames)
				return
			}
			require.Len(t, result.Frames, 2)
			require.Equal(t, "nodes", result.Frames[0].Name)
			require.Equal(t, "edges", result.Frames[1].Name)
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
	for _, mode := range []string{"snapshot", "history", "selected entity history"} {
		history := mode != "snapshot"
		t.Run(mode, func(t *testing.T) {
			relationshipCalls := 0
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/entities") {
					return jsonResponse(200, `{"value":[{"id":"root-id","name":"root-entity","properties":{}},{"id":"parent-id","name":"parent-entity","properties":{}},{"id":"child-id","name":"child-entity","properties":{}}]}`), nil
				}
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
				if strings.HasSuffix(req.URL.Path, "/transitions") {
					return jsonResponse(200, `{"value":[]}`), nil
				}
				name := strings.TrimPrefix(req.URL.Path, "/api/entities/")
				return jsonResponse(200, fmt.Sprintf(`{"entityName":%q,"healthState":"Healthy"}`, name)), nil
			})
			query := testQuery(history)
			if mode == "selected entity history" {
				query.JSON = json.RawMessage(strings.Replace(string(query.JSON), `"queryType":`, `"entityName":"parent-entity","queryType":`, 1))
			}
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{query}, info, client, testAudience, false)
			require.NoError(t, err)
			result := response.Responses["A"]
			require.NoError(t, result.Error)
			require.Equal(t, 2, relationshipCalls)
			if history {
				if mode == "selected entity history" {
					require.Len(t, result.Frames, 2)
					require.Equal(t, "parent-entity", result.Frames[0].Name)
					require.Equal(t, "child-entity", result.Frames[1].Name)
				} else {
					require.Len(t, result.Frames, 3)
				}
				return
			}
			require.Len(t, result.Frames, 2)
			frame := result.Frames[1]
			require.Equal(t, "edges", frame.Name)
			require.Equal(t, "A", frame.RefID)
			require.Equal(t, 2, frame.Rows())
			require.Equal(t, map[string]any{
				"id": "relationship-a", "source": "root-entity", "target": "parent-entity",
			}, frameRecord(t, frame, 0))
			require.Equal(t, map[string]any{
				"id": "relationship-b", "source": "parent-entity", "target": "child-entity",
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
	for _, mode := range []string{"HTTP", "history HTTP", "decode", "missing parent", "missing child", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			info, client := testServices(func(req *http.Request) (*http.Response, error) {
				if strings.HasSuffix(req.URL.Path, "/relationships") {
					switch mode {
					case "HTTP", "history HTTP":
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
			response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), []backend.DataQuery{testQuery(mode == "history HTTP")}, info, client, testAudience, false)
			require.NoError(t, err)
			result := response.Responses["A"]
			require.Error(t, result.Error)
			require.Empty(t, result.Frames)
			switch mode {
			case "decode":
				require.Equal(t, backend.ErrorSourcePlugin, result.ErrorSource)
				require.ErrorContains(t, result.Error, "decode Health Models relationship")
			case "HTTP", "history HTTP":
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
	for _, mode := range []string{"missing model", "invalid model ID", "relative path", "wrong subscription", "missing data-plane URI", "unknown type", "empty type", "invalid range", "missing history start", "missing snapshot end", "missing clients", "invalid ARM URL"} {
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
			case "missing data-plane URI":
				query.JSON = json.RawMessage(fmt.Sprintf(`{"azureHealthModels":{"healthModelResourceId":%q}}`, testModelID))
			case "unknown type":
				query.JSON = json.RawMessage(strings.Replace(string(query.JSON), string(dataquery.AzureHealthModelsQueryTypeEntityHealthHistory), "invalid", 1))
			case "empty type":
				query.JSON = json.RawMessage(strings.Replace(string(query.JSON), string(dataquery.AzureHealthModelsQueryTypeEntityHealthHistory), "", 1))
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
			switch mode {
			case "missing clients":
				info.Services = nil
			case "invalid ARM URL":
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

func TestBackendQueryKeepsMultipleTargetResultsAndErrorsAttributed(t *testing.T) {
	info, client := testServices(armResponse, func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/transitions") {
			return jsonResponse(403, `{"error":{"message":"Cloud Health read access denied"}}`), nil
		}
		return jsonResponse(200, `{"entityName":"child-entity","healthState":"Healthy"}`), nil
	})
	queries := []backend.DataQuery{testQuery(false), testQuery(true), testQuery(false)}
	queries[0].RefID, queries[1].RefID, queries[2].RefID = "graph", "failed-history", "another-graph"
	response, err := (&Datasource{}).ExecuteTimeSeriesQuery(context.Background(), queries, info, client, testAudience, false)
	require.NoError(t, err)
	require.Len(t, response.Responses, 3)
	for _, refID := range []string{"graph", "another-graph"} {
		result := response.Responses[refID]
		require.NoError(t, result.Error)
		require.Len(t, result.Frames, 2)
		for _, frame := range result.Frames {
			require.Equal(t, refID, frame.RefID)
		}
	}
	failure := response.Responses["failed-history"]
	require.ErrorContains(t, failure.Error, "Cloud Health read access denied")
	require.Equal(t, backend.ErrorSourceDownstream, failure.ErrorSource)
	require.Empty(t, failure.Frames)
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
