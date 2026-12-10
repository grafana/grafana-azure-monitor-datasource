package healthmodels

import (
	"fmt"
	"sort"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

type healthModel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Properties struct {
		DataPlaneURI string `json:"dataPlaneUri"`
	} `json:"properties"`
}

type entityDefinition struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Properties *struct {
		DisplayName string `json:"displayName"`
	} `json:"properties"`
	loadError error
}

func (e entityDefinition) displayName() string {
	if e.Properties == nil {
		return ""
	}
	return e.Properties.DisplayName
}

type relationshipDefinition struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Properties struct {
		ParentEntityName string `json:"parentEntityName"`
		ChildEntityName  string `json:"childEntityName"`
	} `json:"properties"`
}

func relationshipsFrame(refID string, relationships []relationshipDefinition) *data.Frame {
	frame := data.NewFrame("relationships",
		data.NewField("relationshipId", nil, []string{}),
		data.NewField("relationshipName", nil, []string{}),
		data.NewField("parentEntityName", nil, []string{}),
		data.NewField("childEntityName", nil, []string{}))
	frame.RefID = refID
	frame.Meta = &data.FrameMeta{PreferredVisualization: data.VisTypeTable}
	for _, relationship := range relationships {
		frame.AppendRow(relationship.ID, relationship.Name, relationship.Properties.ParentEntityName, relationship.Properties.ChildEntityName)
	}
	return frame
}

func entityResponse(refID string, resultFrame *data.Frame, results []entityResult, relationships []relationshipDefinition) backend.DataResponse {
	resultFrame.RefID = refID
	resultFrame.Meta = &data.FrameMeta{PreferredVisualization: data.VisTypeTable}
	failed, firstFailure := 0, ""
	errorSource := backend.ErrorSourceDownstream
	for _, result := range results {
		if result.Error != "" {
			failed++
			if result.ErrorSource != backend.ErrorSourceDownstream {
				errorSource = backend.ErrorSourcePlugin
			}
			if firstFailure == "" {
				firstFailure = result.Error
				if result.EntityName != "" {
					firstFailure = fmt.Sprintf("%s: %s", result.EntityName, result.Error)
				}
			}
		}
	}
	response := backend.DataResponse{}
	if failed > 0 {
		resultFrame.AppendNotices(data.Notice{Severity: data.NoticeSeverityWarning,
			Text: fmt.Sprintf("%d of %d Health Model entity reads failed; see each entity's error field", failed, len(results))})
		if failed == len(results) {
			response = backend.ErrorResponseWithErrorSource(backend.NewErrorWithSource(
				fmt.Errorf("all %d Health Model entity reads failed; first failure: %s", failed, firstFailure), errorSource))
		}
	}
	response.Frames = data.Frames{resultFrame, relationshipsFrame(refID, relationships)}
	return response
}

func snapshotFrame(entities []entityDefinition, results []entityResult, timestamp time.Time) *data.Frame {
	frame := data.NewFrame("snapshots",
		data.NewField("timestamp", nil, []time.Time{}),
		data.NewField("entityId", nil, []string{}),
		data.NewField("entityName", nil, []string{}),
		data.NewField("displayName", nil, []string{}),
		data.NewField("healthState", nil, []*string{}),
		data.NewField("error", nil, []string{}))
	for i, result := range results {
		var state *string
		if result.Error == "" {
			state = &result.Snapshot.HealthState
		}
		frame.AppendRow(timestamp.UTC(), entities[i].ID, result.EntityName, entities[i].displayName(), state, result.Error)
	}
	return frame
}

func historyFrame(entities []entityDefinition, results []entityResult) *data.Frame {
	type row struct {
		timestamp     time.Time
		entity        entityDefinition
		previousState *string
		newState      *string
	}
	var rows []row
	for i, result := range results {
		if result.Error != "" {
			continue
		}
		for _, transition := range result.Transitions {
			rows = append(rows, row{timestamp: transition.OccurredAt.UTC(), entity: entities[i], previousState: &transition.PreviousState, newState: &transition.NewState})
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].timestamp.Before(rows[j].timestamp)
	})
	frame := data.NewFrame("transitions",
		data.NewField("occurredAt", nil, []time.Time{}),
		data.NewField("entityId", nil, []string{}),
		data.NewField("entityName", nil, []string{}),
		data.NewField("displayName", nil, []string{}),
		data.NewField("previousState", nil, []*string{}),
		data.NewField("newState", nil, []*string{}))
	for _, row := range rows {
		frame.AppendRow(row.timestamp, row.entity.ID, row.entity.Name, row.entity.Properties.DisplayName, row.previousState, row.newState)
	}
	return frame
}

func entityErrorsFrame(refID string, entities []entityDefinition, results []entityResult) *data.Frame {
	frame := data.NewFrame("errors",
		data.NewField("entityId", nil, []string{}),
		data.NewField("entityName", nil, []string{}),
		data.NewField("displayName", nil, []string{}),
		data.NewField("error", nil, []string{}))
	frame.RefID = refID
	frame.Meta = &data.FrameMeta{PreferredVisualization: data.VisTypeTable}
	for i, result := range results {
		if result.Error != "" {
			frame.AppendRow(entities[i].ID, result.EntityName, entities[i].displayName(), result.Error)
		}
	}
	return frame
}
