package healthmodels

import (
	"slices"
	"testing"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
	"github.com/stretchr/testify/require"
)

func TestBuildGraphFrames(t *testing.T) {
	entities := []Entity{
		{Name: "frontend", DisplayName: "Service"},
		{Name: "backend", DisplayName: "Service"},
		{Name: "database"},
		{Name: "unknown", DisplayName: "Unknown entity"},
		{Name: "future", DisplayName: "Future entity"},
	}
	relationships := []Relationship{
		{ID: "frontend-backend", Source: "frontend", Target: "backend"},
		{ID: "external-source", Source: "outside", Target: "backend"},
		{ID: "external-target", Source: "frontend", Target: "outside"},
	}
	snapshots := map[string]string{
		"frontend": "Healthy", "backend": "Degraded", "database": "Unhealthy", "unknown": "Unknown", "future": "Recovering",
	}
	frames, err := buildGraphFrames("query-A", entities, relationships, snapshots)
	require.NoError(t, err)
	require.Len(t, frames, 2)
	nodes, edges := frames[0], frames[1]
	require.Equal(t, "nodes", nodes.Name)
	require.Equal(t, "edges", edges.Name)
	require.Equal(t, []string{"id", "title", "subtitle", "mainstat", "color"}, fieldNames(nodes))
	require.Equal(t, []string{"id", "source", "target"}, fieldNames(edges))
	require.Equal(t, []map[string]any{
		{"id": "frontend", "title": "Service", "subtitle": "Healthy", "mainstat": "Healthy", "color": "#73BF69"},
		{"id": "backend", "title": "Service", "subtitle": "Degraded", "mainstat": "Degraded", "color": "#FADE2A"},
		{"id": "database", "title": "database", "subtitle": "Unhealthy", "mainstat": "Unhealthy", "color": "#F2495C"},
		{"id": "unknown", "title": "Unknown entity", "subtitle": "Unknown", "mainstat": "Unknown", "color": "#8E8E8E"},
		{"id": "future", "title": "Future entity", "subtitle": "Recovering", "mainstat": "Recovering", "color": "#8E8E8E"},
	}, frameRecords(t, nodes))
	require.Equal(t, []map[string]any{
		{"id": "frontend-backend", "source": "frontend", "target": "backend"},
	}, frameRecords(t, edges))
	require.Equal(t, "fixed", nodes.Fields[4].Config.Color["mode"])
	for _, frame := range frames {
		require.Equal(t, "query-A", frame.RefID)
		require.Equal(t, data.VisType(data.VisTypeNodeGraph), frame.Meta.PreferredVisualization)
		for _, field := range frame.Fields {
			require.Equal(t, data.FieldTypeString, field.Type())
		}
		_, err := frame.MarshalArrow()
		require.NoError(t, err)
	}
}

func TestBuildHistoryFramesSamples(t *testing.T) {
	start := time.Date(2026, 11, 24, 22, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	transition := func(minutes int, previous, next string) Transition {
		return Transition{OccurredAt: at(minutes), PreviousState: previous, NewState: next}
	}
	tests := []struct {
		name        string
		transitions []Transition
		snapshot    string
		minutes     []int
		states      []data.EnumItemIndex
	}{
		{
			name: "sorts transitions and excludes state context outside the range",
			transitions: []Transition{
				transition(45, "Degraded", "Unhealthy"),
				transition(-10, "Unknown", "Healthy"),
				transition(15, "Healthy", "Degraded"),
				transition(80, "Unhealthy", "Healthy"),
			},
			snapshot: "Unhealthy", minutes: []int{0, 15, 45, 60}, states: []data.EnumItemIndex{0, 1, 2, 2},
		},
		{
			name:     "covers the full range without transitions",
			snapshot: "Degraded", minutes: []int{0, 60}, states: []data.EnumItemIndex{1, 1},
		},
		{
			name:        "uses the snapshot when there are no in-range transitions",
			transitions: []Transition{transition(-10, "Unknown", "Healthy"), transition(80, "Unhealthy", "Healthy")},
			snapshot:    "Unhealthy", minutes: []int{0, 60}, states: []data.EnumItemIndex{2, 2},
		},
		{
			name:        "applies a transition at the range start without duplicate samples",
			transitions: []Transition{transition(0, "Healthy", "Degraded")},
			snapshot:    "Degraded", minutes: []int{0, 60}, states: []data.EnumItemIndex{1, 1},
		},
		{
			name:        "applies a transition at the range end without duplicate samples",
			transitions: []Transition{transition(60, "Healthy", "Degraded")},
			snapshot:    "Degraded", minutes: []int{0, 60}, states: []data.EnumItemIndex{0, 1},
		},
		{
			name: "coalesces equal timestamps and gives the end-time snapshot precedence",
			transitions: []Transition{
				transition(0, "Unknown", "Healthy"),
				transition(30, "Healthy", "Degraded"),
				transition(30, "Degraded", "Unhealthy"),
				transition(60, "Unhealthy", "Degraded"),
			},
			snapshot: "Unhealthy", minutes: []int{0, 30, 60}, states: []data.EnumItemIndex{0, 2, 2},
		},
		{
			name:        "ends with the pinned snapshot rather than the last transition",
			transitions: []Transition{transition(15, "Healthy", "Degraded")},
			snapshot:    "Unknown", minutes: []int{0, 15, 60}, states: []data.EnumItemIndex{0, 1, 3},
		},
		{
			name:        "maps unrecognised states to Unknown",
			transitions: []Transition{transition(15, "Starting", "Stopping")},
			snapshot:    "Unrecognised", minutes: []int{0, 15, 60}, states: []data.EnumItemIndex{3, 3, 3},
		},
		{
			name: "normalises transition timestamps to UTC",
			transitions: []Transition{{
				OccurredAt: at(15).In(time.FixedZone("UTC+2", 2*60*60)), PreviousState: "Healthy", NewState: "Degraded",
			}},
			snapshot: "Degraded", minutes: []int{0, 15, 60}, states: []data.EnumItemIndex{0, 1, 1},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			original := slices.Clone(test.transitions)
			frames, err := buildHistoryFrames("history-A", []Entity{{Name: "entity-one", DisplayName: "Service"}},
				map[string]string{"entity-one": test.snapshot}, map[string][]Transition{"entity-one": test.transitions},
				backend.TimeRange{From: at(0), To: at(60)})
			require.NoError(t, err)
			require.Equal(t, original, test.transitions)
			require.Len(t, frames, 1)
			frame := frames[0]
			require.Equal(t, "entity-one", frame.Name)
			require.Equal(t, "history-A", frame.RefID)
			require.Equal(t, []string{"time", "healthState"}, fieldNames(frame))
			require.Equal(t, data.FieldTypeTime, frame.Fields[0].Type())
			require.Equal(t, data.FieldTypeEnum, frame.Fields[1].Type())
			require.Equal(t, data.FrameTypeTimeSeriesMulti, frame.Meta.Type)
			require.Equal(t, data.VisTypeGraph, frame.Meta.PreferredVisualization)
			require.Equal(t, len(test.minutes), frame.Rows())
			for i, minute := range test.minutes {
				require.Equal(t, at(minute), frame.Fields[0].At(i))
				require.Equal(t, test.states[i], frame.Fields[1].At(i))
			}
			require.Equal(t, data.Labels{"entityName": "entity-one", "displayName": "Service"}, frame.Fields[1].Labels)
			require.Equal(t, "Service (entity-one)", frame.Fields[1].Config.DisplayNameFromDS)
			require.Equal(t, "stepAfter", frame.Fields[1].Config.Custom["lineInterpolation"])
			require.Equal(t, []string{"Healthy", "Degraded", "Unhealthy", "Unknown"}, frame.Fields[1].Config.TypeConfig.Enum.Text)
			require.Equal(t, []string{"#73BF69", "#FADE2A", "#F2495C", "#8E8E8E"}, frame.Fields[1].Config.TypeConfig.Enum.Color)
			_, err = frame.MarshalArrow()
			require.NoError(t, err)
		})
	}
}

func TestBuildHistoryFramesKeepsEntityIdentity(t *testing.T) {
	entities := []Entity{{Name: "entity-one", DisplayName: "Service"}, {Name: "entity-two", DisplayName: "Service"}, {Name: "entity-three"}}
	snapshots := map[string]string{"entity-one": "Healthy", "entity-two": "Unhealthy", "entity-three": "Unknown"}
	histories := map[string][]Transition{"entity-one": {}, "entity-two": {}, "entity-three": {}}
	frames, err := buildHistoryFrames("A", entities, snapshots, histories, testQuery(true).TimeRange)
	require.NoError(t, err)
	require.Len(t, frames, 3)
	for i, expectedLabel := range []string{"Service (entity-one)", "Service (entity-two)", "entity-three"} {
		require.Equal(t, entities[i].Name, frames[i].Name)
		require.Equal(t, entities[i].Name, frames[i].Fields[1].Labels["entityName"])
		require.Equal(t, expectedLabel, frames[i].Fields[1].Config.DisplayNameFromDS)
		require.Equal(t, 2, frames[i].Rows())
	}
}

func TestFrameBuildersRejectIncompleteHealthData(t *testing.T) {
	entity := Entity{Name: "entity-one"}
	for _, snapshots := range []map[string]string{nil, {"entity-one": ""}} {
		frames, err := buildGraphFrames("A", []Entity{entity}, nil, snapshots)
		require.ErrorContains(t, err, "end-time health snapshot")
		require.Nil(t, frames)
		frames, err = buildHistoryFrames("A", []Entity{entity}, snapshots, nil, testQuery(true).TimeRange)
		require.ErrorContains(t, err, "end-time health snapshot")
		require.Nil(t, frames)
	}
	for _, history := range []map[string][]Transition{
		nil,
		{"entity-one": {{PreviousState: "Healthy", NewState: "Degraded"}}},
		{"entity-one": {{OccurredAt: testQuery(true).TimeRange.From, NewState: "Degraded"}}},
		{"entity-one": {{OccurredAt: testQuery(true).TimeRange.From, PreviousState: "Healthy"}}},
	} {
		frames, err := buildHistoryFrames("A", []Entity{entity}, map[string]string{"entity-one": "Healthy"}, history, testQuery(true).TimeRange)
		require.Error(t, err)
		require.Nil(t, frames)
	}
}

func fieldNames(frame *data.Frame) []string {
	names := make([]string, len(frame.Fields))
	for i, field := range frame.Fields {
		names[i] = field.Name
	}
	return names
}

func frameRecords(t *testing.T, frame *data.Frame) []map[string]any {
	t.Helper()
	records := make([]map[string]any, frame.Rows())
	for i := range records {
		records[i] = frameRecord(t, frame, i)
	}
	return records
}
