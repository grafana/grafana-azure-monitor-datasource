package healthmodels

import (
	"context"
	"encoding/json"
	"errors"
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
	endpoint      *url.URL
	entities      []entityDefinition
	relationships []relationshipDefinition
	client        *http.Client
}

type queryResourceLoader func(modelID, dataPlaneURI string, timestamp time.Time) (*queryResources, error)

// selectEntitySubtree skips missing definitions without traversing their descendants.
func (r *queryResources) selectEntitySubtree(entityName string) (*queryResources, error) {
	if entityName == "" {
		return r, nil
	}
	byName := make(map[string]entityDefinition, len(r.entities))
	for _, entity := range r.entities {
		byName[entity.Name] = entity
	}
	children := make(map[string][]string)
	for _, relationship := range r.relationships {
		parent, child := relationship.Properties.ParentEntityName, relationship.Properties.ChildEntityName
		children[parent] = append(children[parent], child)
	}
	selected := *r
	selected.entities = nil
	selected.relationships = nil
	names := []string{entityName}
	seen := make(map[string]bool)
	for i := 0; i < len(names); i++ {
		name := names[i]
		entity, exists := byName[name]
		if !exists || seen[name] {
			continue
		}
		if entity.loadError != nil {
			return nil, entity.loadError
		}
		seen[name] = true
		selected.entities = append(selected.entities, entity)
		names = append(names, children[name]...)
	}
	for _, relationship := range r.relationships {
		if seen[relationship.Properties.ParentEntityName] && seen[relationship.Properties.ChildEntityName] {
			selected.relationships = append(selected.relationships, relationship)
		}
	}
	return &selected, nil
}

func (d *Datasource) ResourceRequest(rw http.ResponseWriter, _ *http.Request, _ *http.Client) (http.ResponseWriter, error) {
	return rw, fmt.Errorf("query execution is required to access Health Models data")
}

func (d *Datasource) ExecuteTimeSeriesQuery(ctx context.Context, queries []backend.DataQuery, info types.DatasourceInfo, client *http.Client, audience string, _ bool) (*backend.QueryDataResponse, error) {
	type resourceKey struct {
		modelID      string
		dataPlaneURI string
		timestamp    time.Time
	}
	cache := make(map[resourceKey]*queryResources)
	loadResources := func(modelID, dataPlaneURI string, timestamp time.Time) (*queryResources, error) {
		key := resourceKey{modelID: strings.ToLower(modelID), dataPlaneURI: dataPlaneURI, timestamp: timestamp.UTC()}
		if resources, ok := cache[key]; ok {
			return resources, nil
		}
		resources, err := loadQueryResources(ctx, modelID, dataPlaneURI, timestamp, info, client, audience)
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
		return backend.DataResponse{}, backend.DownstreamErrorf("select a Health Model")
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
	queryType := dataquery.AzureHealthModelsQueryTypeEntityHealthSnapshot
	if healthQuery.QueryType != nil {
		queryType = *healthQuery.QueryType
	}
	entityName := ""
	if healthQuery.EntityName != nil {
		entityName = *healthQuery.EntityName
		if entityName != "" && !entityNamePattern.MatchString(entityName) {
			return backend.DataResponse{}, backend.DownstreamErrorf("select a valid Health Model entity")
		}
	}
	if healthQuery.DataPlaneUri == nil || *healthQuery.DataPlaneUri == "" {
		return backend.DataResponse{}, backend.DownstreamErrorf("the selected Health Model is missing its data-plane URI")
	}
	dataPlaneURI := *healthQuery.DataPlaneUri
	switch queryType {
	case dataquery.AzureHealthModelsQueryTypeEntityHealthSnapshot:
		return executeSnapshotQuery(ctx, query, modelID, entityName, dataPlaneURI, loadResources)
	case dataquery.AzureHealthModelsQueryTypeEntityHealthHistory:
		return executeHistoryQuery(ctx, query, modelID, entityName, dataPlaneURI, loadResources)
	default:
		return backend.DataResponse{}, backend.DownstreamErrorf("unsupported Health Models query type: %s", queryType)
	}
}

func executeSnapshotQuery(ctx context.Context, query backend.DataQuery, modelID, entityName, dataPlaneURI string, loadResources queryResourceLoader) (backend.DataResponse, error) {
	if query.TimeRange.To.IsZero() {
		return backend.DataResponse{}, backend.DownstreamErrorf("Health Models requires a valid query time range")
	}
	resources, err := loadResources(modelID, dataPlaneURI, query.TimeRange.To)
	if err != nil {
		return backend.DataResponse{}, err
	}
	resources, err = resources.selectEntitySubtree(entityName)
	if err != nil {
		return backend.DataResponse{}, err
	}
	snapshots, results, err := readSnapshotStates(ctx, resources, query.TimeRange.To)
	if err != nil {
		return backend.DataResponse{}, err
	}
	notice, err := entityResultsNotice("snapshot", results, true)
	if err != nil {
		return backend.DataResponse{}, err
	}
	frames, err := buildGraphFrames(query.RefID, resources.entities, resources.relationships, snapshots, query.TimeRange.To)
	if err != nil {
		return backend.DataResponse{}, err
	}
	if notice != nil {
		frames[0].AppendNotices(*notice)
	}
	return backend.DataResponse{Frames: frames}, nil
}

func executeHistoryQuery(ctx context.Context, query backend.DataQuery, modelID, entityName, dataPlaneURI string, loadResources queryResourceLoader) (backend.DataResponse, error) {
	if query.TimeRange.To.IsZero() || query.TimeRange.From.IsZero() || !query.TimeRange.From.Before(query.TimeRange.To) {
		return backend.DataResponse{}, backend.DownstreamErrorf("Health Models requires a valid query time range")
	}
	resources, err := loadResources(modelID, dataPlaneURI, query.TimeRange.To)
	if err != nil {
		return backend.DataResponse{}, err
	}
	resources, err = resources.selectEntitySubtree(entityName)
	if err != nil {
		return backend.DataResponse{}, err
	}
	snapshots, snapshotResults, err := readSnapshotStates(ctx, resources, query.TimeRange.To)
	if err != nil {
		return backend.DataResponse{}, err
	}
	notice, err := entityResultsNotice("snapshot", snapshotResults, false)
	if err != nil {
		return backend.DataResponse{}, err
	}
	results, err := readEntities(ctx, resources.entities, func(name string) entityResult {
		return readEntityHistory(ctx, resources.client, resources.endpoint, name, query.TimeRange)
	})
	if err != nil {
		return backend.DataResponse{}, err
	}
	historyNotice, err := entityResultsNotice("history", results, true)
	if err != nil {
		return backend.DataResponse{}, err
	}
	histories := make(map[string][]entityTransition, len(results))
	for _, result := range results {
		histories[result.EntityName] = result.Transitions
		if result.Error != "" {
			// An end-time snapshot cannot fill in a failed history read.
			delete(snapshots, result.EntityName)
		}
	}
	frames, err := buildHistoryFrames(query.RefID, resources.entities, snapshots, histories, query.TimeRange)
	if err != nil {
		return backend.DataResponse{}, err
	}
	if notice == nil {
		notice = historyNotice
	} else if historyNotice != nil {
		notice.Text += "\n" + historyNotice.Text
	}
	var response backend.DataResponse
	if notice != nil {
		response = backend.ErrorResponseWithErrorSource(errors.Join(
			entityResultsError("snapshot", snapshotResults),
			entityResultsError("history", results),
		))
		if len(frames) > 0 {
			frames[0].AppendNotices(*notice)
		}
	}
	response.Frames = frames
	return response, nil
}

func loadQueryResources(ctx context.Context, modelID, dataPlaneURI string, timestamp time.Time, info types.DatasourceInfo, client *http.Client, audience string) (*queryResources, error) {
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
	endpoint, err := ValidateEndpoint(dataPlaneURI, audience)
	if err != nil {
		return nil, backend.DownstreamError(fmt.Errorf("invalid Health Models data-plane URI: %w", err))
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
			continue
		}
	}
	relationshipURL := modelURL.JoinPath("relationships")
	relationshipURL.RawQuery = modelURL.RawQuery
	relationshipRecords, err := getPages(ctx, &armClient, relationshipURL)
	if err != nil {
		return nil, err
	}
	relationships := make([]relationshipDefinition, 0, len(relationshipRecords))
	seenRelationships := make(map[string]bool)
	for _, raw := range relationshipRecords {
		var relationship relationshipDefinition
		if err := json.Unmarshal(raw, &relationship); err != nil {
			return nil, backend.PluginError(fmt.Errorf("decode Health Models relationship: %w", err))
		}
		if relationship.ID == "" || relationship.Name == "" || relationship.Properties.ParentEntityName == "" || relationship.Properties.ChildEntityName == "" {
			return nil, backend.DownstreamErrorf("the relationship list contains a malformed relationship")
		}
		name := strings.ToLower(relationship.Name)
		if seenRelationships[name] {
			return nil, backend.DownstreamErrorf("duplicate Health Models relationship name %q", relationship.Name)
		}
		seenRelationships[name] = true
		relationships = append(relationships, relationship)
	}
	return &queryResources{endpoint: endpoint, entities: entities, relationships: relationships, client: &healthClient}, nil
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

func readSnapshotStates(ctx context.Context, resources *queryResources, timestamp time.Time) (map[string]string, []entityResult, error) {
	results, err := readEntities(ctx, resources.entities, func(name string) entityResult {
		return readEntitySnapshot(ctx, resources.client, resources.endpoint, name, timestamp)
	})
	if err != nil {
		return nil, nil, err
	}
	states := make(map[string]string, len(results))
	for _, result := range results {
		if result.Error == "" {
			states[result.EntityName] = result.Snapshot.HealthState
		}
	}
	return states, results, nil
}
