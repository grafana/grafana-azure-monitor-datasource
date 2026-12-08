package healthmodels

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"golang.org/x/sync/errgroup"

	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/kinds/dataquery"
	"github.com/grafana/grafana-azure-monitor-datasource/pkg/azuremonitor/types"
)

const maxConcurrentReads = 10

var modelIDPattern = regexp.MustCompile(`(?i)^/subscriptions/[^/%?#]+/resourcegroups/[^/%?#]+/providers/microsoft\.cloudhealth/healthmodels/[^/%?#]+$`)
var entityNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{1,258}[a-zA-Z0-9]$`)

type Datasource struct{}

type queryResources struct {
	endpoint            *url.URL
	entities            []entityDefinition
	relationships       []relationshipDefinition
	relationshipsLoaded bool
	client              *http.Client
	armClient           *http.Client
	modelURL            *url.URL
}

type queryResourceLoader func(modelID string, timestamp time.Time) (*queryResources, error)

func (d *Datasource) ResourceRequest(rw http.ResponseWriter, _ *http.Request, _ *http.Client) (http.ResponseWriter, error) {
	return rw, fmt.Errorf("query execution is required to access Health Models data")
}

func (d *Datasource) ExecuteTimeSeriesQuery(ctx context.Context, queries []backend.DataQuery, info types.DatasourceInfo, client *http.Client, audience string, _ bool) (*backend.QueryDataResponse, error) {
	type resourceKey struct {
		modelID   string
		timestamp time.Time
	}
	cache := make(map[resourceKey]*queryResources)
	loadResources := func(modelID string, timestamp time.Time) (*queryResources, error) {
		key := resourceKey{modelID: strings.ToLower(modelID), timestamp: timestamp.UTC()}
		if resources, ok := cache[key]; ok {
			return resources, nil
		}
		resources, err := loadQueryResources(ctx, modelID, timestamp, info, client, audience)
		if err == nil {
			cache[key] = resources
		}
		return resources, err
	}
	response := backend.NewQueryDataResponse()
	for _, query := range queries {
		result, err := executeQuery(ctx, query, loadResources)
		if err != nil {
			result = backend.ErrorResponseWithErrorSource(err)
		}
		response.Responses[query.RefID] = result
	}
	return response, nil
}

func executeQuery(ctx context.Context, query backend.DataQuery, loadResources queryResourceLoader) (backend.DataResponse, error) {
	var model dataquery.AzureMonitorQuery
	if err := json.Unmarshal(query.JSON, &model); err != nil {
		return backend.DataResponse{}, backend.PluginError(fmt.Errorf("decode Health Models query: %w", err))
	}
	healthQuery := model.AzureHealthModels
	if healthQuery == nil || healthQuery.HealthModelResourceId == nil {
		return backend.DataResponse{}, backend.DownstreamErrorf("select an Azure Monitor Health Model")
	}
	modelID := *healthQuery.HealthModelResourceId
	if !modelIDPattern.MatchString(modelID) {
		return backend.DataResponse{}, backend.DownstreamErrorf("healthModelResourceId must be a full Health Model ARM resource ID")
	}
	for _, part := range strings.Split(modelID, "/") {
		if part == "." || part == ".." {
			return backend.DataResponse{}, backend.DownstreamErrorf("Health Model resource ID must not contain relative path segments")
		}
	}
	if model.Subscription != nil && *model.Subscription != "" && !strings.EqualFold(*model.Subscription, strings.Split(modelID, "/")[2]) {
		return backend.DataResponse{}, backend.DownstreamErrorf("the selected Health Model does not belong to the selected subscription")
	}
	format := dataquery.AzureHealthModelsResultFormatModelGraph
	if healthQuery.ResultFormat != nil {
		format = *healthQuery.ResultFormat
	}
	switch format {
	case dataquery.AzureHealthModelsResultFormatModelGraph:
		return executeSnapshotQuery(ctx, query, modelID, loadResources)
	case dataquery.AzureHealthModelsResultFormatTimeSeries:
		return executeHistoryQuery(ctx, query, modelID, loadResources)
	default:
		return backend.DataResponse{}, backend.DownstreamErrorf("unsupported Health Models result format %q; use modelGraph or timeSeries", format)
	}
}

func executeSnapshotQuery(ctx context.Context, query backend.DataQuery, modelID string, loadResources queryResourceLoader) (backend.DataResponse, error) {
	if query.TimeRange.To.IsZero() {
		return backend.DataResponse{}, backend.DownstreamErrorf("Health Models requires a valid query time range")
	}
	resources, err := loadResources(modelID, query.TimeRange.To)
	if err != nil {
		return backend.DataResponse{}, err
	}
	if err := loadQueryRelationships(ctx, resources); err != nil {
		return backend.DataResponse{}, err
	}
	snapshots, err := readSnapshotStates(ctx, resources, query.TimeRange.To)
	if err != nil {
		return backend.DataResponse{}, err
	}
	relationships := make([]Relationship, len(resources.relationships))
	for i, relationship := range resources.relationships {
		relationships[i] = Relationship{
			ID: relationship.ID, Source: relationship.Properties.ParentEntityName, Target: relationship.Properties.ChildEntityName,
		}
	}
	frames, err := buildGraphFrames(query.RefID, frameEntities(resources.entities), relationships, snapshots)
	if err != nil {
		return backend.DataResponse{}, err
	}
	return backend.DataResponse{Frames: frames}, nil
}

func executeHistoryQuery(ctx context.Context, query backend.DataQuery, modelID string, loadResources queryResourceLoader) (backend.DataResponse, error) {
	if query.TimeRange.To.IsZero() || query.TimeRange.From.IsZero() || !query.TimeRange.From.Before(query.TimeRange.To) {
		return backend.DataResponse{}, backend.DownstreamErrorf("Health Models requires a valid query time range")
	}
	resources, err := loadResources(modelID, query.TimeRange.To)
	if err != nil {
		return backend.DataResponse{}, err
	}
	snapshots, err := readSnapshotStates(ctx, resources, query.TimeRange.To)
	if err != nil {
		return backend.DataResponse{}, err
	}
	results, err := readEntities(ctx, resources.entities, func(name string) entityResult {
		return readEntityHistory(ctx, resources.client, resources.endpoint, name, query.TimeRange)
	})
	if err != nil {
		return backend.DataResponse{}, err
	}
	if err := entityResultsError("history", results); err != nil {
		return backend.DataResponse{}, err
	}
	histories := make(map[string][]Transition, len(results))
	for _, result := range results {
		transitions := make([]Transition, len(result.Transitions))
		for i, transition := range result.Transitions {
			transitions[i] = Transition(transition)
		}
		histories[result.EntityName] = transitions
	}
	frames, err := buildHistoryFrames(query.RefID, frameEntities(resources.entities), snapshots, histories, query.TimeRange)
	if err != nil {
		return backend.DataResponse{}, err
	}
	return backend.DataResponse{Frames: frames}, nil
}

func loadQueryResources(ctx context.Context, modelID string, timestamp time.Time, info types.DatasourceInfo, client *http.Client, audience string) (*queryResources, error) {
	arm, ok := info.Services[types.RouteAzureMonitor]
	if !ok || arm.HTTPClient == nil || client == nil {
		return nil, backend.DownstreamErrorf("Health Models requires configured ARM and Cloud Health clients")
	}
	armClient, healthClient := *arm.HTTPClient, *client
	armClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	healthClient.CheckRedirect = armClient.CheckRedirect
	params := url.Values{"api-version": {ARMApiVersion}, "timestamp": {timestamp.UTC().Format(time.RFC3339Nano)}}
	modelURL, err := requestURL(arm.URL, modelID, params)
	if err != nil {
		return nil, backend.DownstreamError(err)
	}
	var metadata healthModel
	if err := getJSON(ctx, &armClient, modelURL, &metadata); err != nil {
		return nil, err
	}
	if !strings.EqualFold(metadata.ID, modelID) || metadata.Name == "" {
		return nil, backend.DownstreamErrorf("metadata for Azure Monitor Health Models is missing its expected id or name")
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
			entity.loadError = backend.PluginError(fmt.Errorf("decode Health Models entity list entry %d: %w", i+1, err))
		} else if entity.ID == "" || !entityNamePattern.MatchString(entity.Name) || entity.Properties == nil {
			entity.loadError = backend.DownstreamErrorf("malformed Health Models entity list entry %d", i+1)
		} else if seen[entity.Name] {
			entity.loadError = backend.DownstreamErrorf("duplicate Health Models entity name %q", entity.Name)
		} else {
			seen[entity.Name] = true
		}
	}
	return &queryResources{
		endpoint: endpoint, entities: entities, client: &healthClient, armClient: &armClient, modelURL: modelURL,
	}, nil
}

func loadQueryRelationships(ctx context.Context, resources *queryResources) error {
	if resources.relationshipsLoaded {
		return nil
	}
	relationshipURL := resources.modelURL.JoinPath("relationships")
	relationshipURL.RawQuery = resources.modelURL.RawQuery
	relationshipRecords, err := getPages(ctx, resources.armClient, relationshipURL)
	if err != nil {
		return err
	}
	relationships := make([]relationshipDefinition, len(relationshipRecords))
	seenRelationships := make(map[string]bool)
	for i, raw := range relationshipRecords {
		relationship := &relationships[i]
		if err := json.Unmarshal(raw, relationship); err != nil {
			return backend.PluginError(fmt.Errorf("decode Health Models relationship: %w", err))
		}
		if relationship.ID == "" || relationship.Name == "" || relationship.Properties.ParentEntityName == "" || relationship.Properties.ChildEntityName == "" {
			return backend.DownstreamErrorf("the relationship list contains a malformed relationship")
		}
		name := strings.ToLower(relationship.Name)
		if seenRelationships[name] {
			return backend.DownstreamErrorf("duplicate Health Models relationship name %q", relationship.Name)
		}
		seenRelationships[name] = true
	}
	resources.relationships = relationships
	resources.relationshipsLoaded = true
	return nil
}

func readEntities(ctx context.Context, entities []entityDefinition, read func(string) entityResult) ([]entityResult, error) {
	results := make([]entityResult, len(entities))
	var group errgroup.Group
	group.SetLimit(maxConcurrentReads)
	for i := range entities {
		if entity := entities[i]; entity.loadError != nil {
			results[i] = entityFailure(entity.Name, entity.loadError)
			continue
		}
		group.Go(func() error {
			if err := ctx.Err(); err != nil {
				return backend.DownstreamError(err)
			}
			results[i] = read(entities[i].Name)
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, backend.DownstreamError(err)
	}
	return results, nil
}

func readSnapshotStates(ctx context.Context, resources *queryResources, timestamp time.Time) (map[string]string, error) {
	results, err := readEntities(ctx, resources.entities, func(name string) entityResult {
		return readEntitySnapshot(ctx, resources.client, resources.endpoint, name, timestamp)
	})
	if err != nil {
		return nil, err
	}
	if err := entityResultsError("snapshot", results); err != nil {
		return nil, err
	}
	states := make(map[string]string, len(results))
	for _, result := range results {
		states[result.EntityName] = result.Snapshot.HealthState
	}
	return states, nil
}

func frameEntities(entities []entityDefinition) []Entity {
	result := make([]Entity, len(entities))
	for i, entity := range entities {
		result[i] = Entity{Name: entity.Name, DisplayName: entity.Properties.DisplayName}
	}
	return result
}

func entityResultsError(operation string, results []entityResult) error {
	var failures []string
	pluginError := false
	for _, result := range results {
		if result.Error == "" {
			continue
		}
		failures = append(failures, fmt.Sprintf("%s: %s", result.EntityName, result.Error))
		pluginError = pluginError || result.ErrorSource == backend.ErrorSourcePlugin
	}
	if len(failures) == 0 {
		return nil
	}
	err := fmt.Errorf("querying Azure Monitor Health Models: %s failed for %d of %d entities: %s", operation, len(failures), len(results), strings.Join(failures, "; "))
	if pluginError {
		return backend.PluginError(err)
	}
	return backend.DownstreamError(err)
}
