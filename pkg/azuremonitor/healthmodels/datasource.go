package healthmodels

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/kinds/dataquery"
	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/types"
)

const maxConcurrentReads = 10

var modelIDPattern = regexp.MustCompile(`(?i)^/subscriptions/[^/%?#]+/resourcegroups/[^/%?#]+/providers/microsoft\.cloudhealth/healthmodels/[^/%?#]+$`)
var entityNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{1,258}[a-zA-Z0-9]$`)

type Datasource struct{}

type queryResources struct {
	endpoint      *url.URL
	entities      []entityDefinition
	relationships []relationshipDefinition
	client        *http.Client
}

func (d *Datasource) ResourceRequest(rw http.ResponseWriter, _ *http.Request, _ *http.Client) (http.ResponseWriter, error) {
	return rw, fmt.Errorf("Health Models data is only available through query execution")
}

func (d *Datasource) ExecuteTimeSeriesQuery(ctx context.Context, queries []backend.DataQuery, info types.DatasourceInfo, client *http.Client, audience string, _ bool) (*backend.QueryDataResponse, error) {
	response := backend.NewQueryDataResponse()
	for _, query := range queries {
		result, err := executeQuery(ctx, query, info, client, audience)
		if err != nil {
			if !backend.IsPluginError(err) {
				err = backend.DownstreamError(err)
			}
			result = backend.ErrorResponseWithErrorSource(err)
		}
		response.Responses[query.RefID] = result
	}
	return response, nil
}

func executeQuery(ctx context.Context, query backend.DataQuery, info types.DatasourceInfo, client *http.Client, audience string) (backend.DataResponse, error) {
	var model dataquery.AzureMonitorQuery
	if err := json.Unmarshal(query.JSON, &model); err != nil {
		return backend.DataResponse{}, backend.PluginError(fmt.Errorf("decode Health Models query: %w", err))
	}
	healthQuery := model.AzureHealthModels
	if healthQuery == nil || healthQuery.HealthModelResourceId == nil || healthQuery.QueryType == nil {
		return backend.DataResponse{}, fmt.Errorf("select a Health Model and query type")
	}
	modelID := *healthQuery.HealthModelResourceId
	if !modelIDPattern.MatchString(modelID) {
		return backend.DataResponse{}, fmt.Errorf("healthModelResourceId must be a full Health Model ARM resource ID")
	}
	for _, part := range strings.Split(modelID, "/") {
		if part == "." || part == ".." {
			return backend.DataResponse{}, fmt.Errorf("Health Model resource ID must not contain relative path segments")
		}
	}
	if model.Subscription != nil && *model.Subscription != "" && !strings.EqualFold(*model.Subscription, strings.Split(modelID, "/")[2]) {
		return backend.DataResponse{}, fmt.Errorf("the selected Health Model does not belong to the selected subscription")
	}
	switch *healthQuery.QueryType {
	case dataquery.AzureHealthModelsQueryTypeEntityHealthSnapshot:
		return executeSnapshotQuery(ctx, query, modelID, info, client, audience)
	case dataquery.AzureHealthModelsQueryTypeEntityHealthHistory:
		return executeHistoryQuery(ctx, query, modelID, info, client, audience)
	default:
		return backend.DataResponse{}, fmt.Errorf("unsupported Health Models query type: %s", *healthQuery.QueryType)
	}
}

func executeSnapshotQuery(ctx context.Context, query backend.DataQuery, modelID string, info types.DatasourceInfo, client *http.Client, audience string) (backend.DataResponse, error) {
	if query.TimeRange.To.IsZero() {
		return backend.DataResponse{}, fmt.Errorf("Health Models requires a valid query time range")
	}
	resources, err := loadQueryResources(ctx, modelID, query.TimeRange.To, info, client, audience)
	if err != nil {
		return backend.DataResponse{}, err
	}
	results, err := readEntities(ctx, resources.entities, func(name string) entityResult {
		return readEntitySnapshot(ctx, resources.client, resources.endpoint, name, query.TimeRange.To)
	})
	if err != nil {
		return backend.DataResponse{}, err
	}
	frame := snapshotFrame(resources.entities, results, query.TimeRange.To)
	return entityResponse(query.RefID, frame, results, resources.relationships), nil
}

func executeHistoryQuery(ctx context.Context, query backend.DataQuery, modelID string, info types.DatasourceInfo, client *http.Client, audience string) (backend.DataResponse, error) {
	if query.TimeRange.To.IsZero() || query.TimeRange.From.IsZero() || !query.TimeRange.From.Before(query.TimeRange.To) {
		return backend.DataResponse{}, fmt.Errorf("Health Models requires a valid query time range")
	}
	resources, err := loadQueryResources(ctx, modelID, query.TimeRange.To, info, client, audience)
	if err != nil {
		return backend.DataResponse{}, err
	}
	results, err := readEntities(ctx, resources.entities, func(name string) entityResult {
		return readEntityHistory(ctx, resources.client, resources.endpoint, name, query.TimeRange)
	})
	if err != nil {
		return backend.DataResponse{}, err
	}
	frame := historyFrame(resources.entities, results)
	response := entityResponse(query.RefID, frame, results, resources.relationships)
	errors := entityErrorsFrame(query.RefID, resources.entities, results)
	if errors.Rows() > 0 {
		response.Frames = append(response.Frames, errors)
	}
	return response, nil
}

func loadQueryResources(ctx context.Context, modelID string, timestamp time.Time, info types.DatasourceInfo, client *http.Client, audience string) (*queryResources, error) {
	arm, ok := info.Services[types.RouteAzureMonitor]
	if !ok || arm.HTTPClient == nil || client == nil {
		return nil, fmt.Errorf("Health Models requires configured ARM and Cloud Health clients")
	}
	armClient, healthClient := *arm.HTTPClient, *client
	armClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	healthClient.CheckRedirect = armClient.CheckRedirect
	params := url.Values{"api-version": {ARMApiVersion}, "timestamp": {timestamp.UTC().Format(time.RFC3339Nano)}}
	modelURL, err := requestURL(arm.URL, modelID, params)
	if err != nil {
		return nil, err
	}
	var metadata healthModel
	if err := getJSON(ctx, &armClient, modelURL, &metadata); err != nil {
		return nil, err
	}
	if !strings.EqualFold(metadata.ID, modelID) || metadata.Name == "" {
		return nil, fmt.Errorf("Health Model metadata is missing its expected id or name")
	}
	endpoint, err := ValidateEndpoint(metadata.Properties.DataPlaneURI, audience)
	if err != nil {
		return nil, fmt.Errorf("invalid ARM properties.dataPlaneUri: %w", err)
	}
	entityURL := modelURL.JoinPath("entities")
	entityURL.RawQuery = modelURL.RawQuery
	entityRecords, err := getPages(ctx, &armClient, entityURL)
	if err != nil {
		return nil, err
	}
	entities := make([]entityDefinition, len(entityRecords))
	seen := make(map[string]bool)
	for i, raw := range entityRecords {
		entity := &entities[i]
		if err := json.Unmarshal(raw, entity); err != nil {
			return nil, backend.PluginError(fmt.Errorf("decode Health Models entity: %w", err))
		}
		if entity.ID == "" || !entityNamePattern.MatchString(entity.Name) || entity.Properties == nil || seen[entity.Name] {
			return nil, fmt.Errorf("the entity list contains a malformed or duplicate entity")
		}
		seen[entity.Name] = true
	}
	relationshipURL := modelURL.JoinPath("relationships")
	relationshipURL.RawQuery = modelURL.RawQuery
	relationshipRecords, err := getPages(ctx, &armClient, relationshipURL)
	if err != nil {
		return nil, err
	}
	relationships := make([]relationshipDefinition, len(relationshipRecords))
	for i, raw := range relationshipRecords {
		relationship := &relationships[i]
		if err := json.Unmarshal(raw, relationship); err != nil {
			return nil, backend.PluginError(fmt.Errorf("decode Health Models relationship: %w", err))
		}
		if relationship.ID == "" || relationship.Name == "" || relationship.Properties.ParentEntityName == "" || relationship.Properties.ChildEntityName == "" {
			return nil, fmt.Errorf("the relationship list contains a malformed relationship")
		}
	}
	return &queryResources{endpoint: endpoint, entities: entities, relationships: relationships, client: &healthClient}, nil
}

func readEntities(ctx context.Context, entities []entityDefinition, read func(string) entityResult) ([]entityResult, error) {
	results := make([]entityResult, len(entities))
	for offset := 0; offset < len(entities); offset += maxConcurrentReads {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var group sync.WaitGroup
		for i := offset; i < min(offset+maxConcurrentReads, len(entities)); i++ {
			group.Go(func() {
				results[i] = read(entities[i].Name)
			})
		}
		group.Wait()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return results, nil
}
