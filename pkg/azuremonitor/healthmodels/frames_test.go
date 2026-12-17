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
	entities := []entityDefinition{
		testFrameEntity("frontend", "Service"),
		testFrameEntity("backend", "Service"),
		testFrameEntity("database", ""),
		testFrameEntity("unknown", "Unknown entity"),
		testFrameEntity("future", "Future entity"),
	}
	relationships := []relationshipDefinition{
		testFrameRelationship("frontend-backend", "frontend", "backend"),
		testFrameRelationship("external-source", "outside", "backend"),
		testFrameRelationship("external-target", "frontend", "outside"),
	}
	snapshots := map[string]string{
		"frontend": "Healthy", "backend": "Degraded", "database": "Unhealthy", "unknown": "Unknown", "future": "Recovering",
	}
	timestamp := time.Date(2026, 11, 24, 23, 0, 0, 123000000, time.UTC).In(time.FixedZone("UTC+2", 2*60*60))
	frames, err := buildGraphFrames("query-A", entities, relationships, snapshots, timestamp)
	require.NoError(t, err)
	require.Len(t, frames, 2)
	nodes, edges := frames[0], frames[1]
	require.Equal(t, "nodes", nodes.Name)
	require.Equal(t, "edges", edges.Name)
	require.Equal(t, []string{"id", "title", "subtitle", "mainstat", "arc__unhealthy", "arc__healthy", "arc__degraded", "arc__unknown", "detail__snapshotTime"}, fieldNames(nodes))
	require.Equal(t, []string{"id", "source", "target"}, fieldNames(edges))
	require.Equal(t, []map[string]any{
		{"id": "frontend", "title": "Service", "subtitle": "", "mainstat": "Healthy", "arc__unhealthy": float64(0), "arc__healthy": float64(1), "arc__degraded": float64(0), "arc__unknown": float64(0), "detail__snapshotTime": "2026-11-24T23:00:00.123Z"},
		{"id": "backend", "title": "Service", "subtitle": "", "mainstat": "Degraded", "arc__unhealthy": float64(0), "arc__healthy": float64(0), "arc__degraded": float64(1), "arc__unknown": float64(0), "detail__snapshotTime": "2026-11-24T23:00:00.123Z"},
		{"id": "database", "title": "database", "subtitle": "", "mainstat": "Unhealthy", "arc__unhealthy": float64(1), "arc__healthy": float64(0), "arc__degraded": float64(0), "arc__unknown": float64(0), "detail__snapshotTime": "2026-11-24T23:00:00.123Z"},
		{"id": "unknown", "title": "Unknown entity", "subtitle": "", "mainstat": "Unknown", "arc__unhealthy": float64(0), "arc__healthy": float64(0), "arc__degraded": float64(0), "arc__unknown": float64(1), "detail__snapshotTime": "2026-11-24T23:00:00.123Z"},
		{"id": "future", "title": "Future entity", "subtitle": "", "mainstat": "Recovering", "arc__unhealthy": float64(0), "arc__healthy": float64(0), "arc__degraded": float64(0), "arc__unknown": float64(1), "detail__snapshotTime": "2026-11-24T23:00:00.123Z"},
	}, frameRecords(t, nodes))
	require.Equal(t, []map[string]any{
		{"id": "frontend-backend", "source": "frontend", "target": "backend"},
	}, frameRecords(t, edges))
	for i, state := range []struct{ name, color string }{
		{"Unhealthy", "#F2495C"},
		{"Healthy", "#73BF69"},
		{"Degraded", "#FADE2A"},
		{"Unknown", "#8E8E8E"},
	} {
		field := nodes.Fields[i+4]
		require.Equal(t, data.FieldTypeFloat64, field.Type())
		require.Equal(t, state.name, field.Config.DisplayName)
		require.Equal(t, map[string]any{"mode": "fixed", "fixedColor": state.color}, field.Config.Color)
	}
	require.Equal(t, "Snapshot at 2026-11-24T23:00:00.123Z", nodes.Fields[3].Config.DisplayName)
	require.Equal(t, "Snapshot time (range end)", nodes.Fields[8].Config.DisplayName)
	require.Len(t, nodes.Meta.Notices, 1)
	require.Equal(t, data.NoticeSeverityInfo, nodes.Meta.Notices[0].Severity)
	require.Contains(t, nodes.Meta.Notices[0].Text, "snapshots show entity health at the end of the selected time range")
	require.Contains(t, nodes.Meta.Notices[0].Text, "timelines show entity health changes over the entire selected time range")
	for _, frame := range frames {
		require.Equal(t, "query-A", frame.RefID)
		require.Equal(t, data.VisType(data.VisTypeNodeGraph), frame.Meta.PreferredVisualization)
		_, err := frame.MarshalArrow()
		require.NoError(t, err)
	}
}

func TestBuildHistoryFramesSamples(t *testing.T) {
	start := time.Date(2026, 11, 24, 22, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	transition := func(minutes int, previous, next string) entityTransition {
		return entityTransition{OccurredAt: at(minutes), PreviousState: previous, NewState: next}
	}
	tests := []struct {
		name        string
		transitions []entityTransition
		snapshot    string
		minutes     []int
		states      []int32
	}{
		{
			name: "sorts transitions and excludes state context outside the range",
			transitions: []entityTransition{
				transition(45, "Degraded", "Unhealthy"),
				transition(-10, "Unknown", "Healthy"),
				transition(15, "Healthy", "Degraded"),
				transition(80, "Unhealthy", "Healthy"),
			},
			snapshot: "Unhealthy", minutes: []int{0, 15, 45, 60}, states: []int32{0, 1, 2, 2},
		},
		{
			name:     "covers the full range without transitions",
			snapshot: "Degraded", minutes: []int{0, 60}, states: []int32{1, 1},
		},
		{
			name:        "uses the snapshot when there are no in-range transitions",
			transitions: []entityTransition{transition(-10, "Unknown", "Healthy"), transition(80, "Unhealthy", "Healthy")},
			snapshot:    "Unhealthy", minutes: []int{0, 60}, states: []int32{2, 2},
		},
		{
			name:        "applies a transition at the range start without duplicate samples",
			transitions: []entityTransition{transition(0, "Healthy", "Degraded")},
			snapshot:    "Degraded", minutes: []int{0, 60}, states: []int32{1, 1},
		},
		{
			name:        "applies a transition at the range end without duplicate samples",
			transitions: []entityTransition{transition(60, "Healthy", "Degraded")},
			snapshot:    "Degraded", minutes: []int{0, 60}, states: []int32{0, 1},
		},
		{
			name: "uses the correct initial and final states for newest-first equal timestamps",
			transitions: []entityTransition{
				transition(30, "Degraded", "Unhealthy"),
				transition(30, "Healthy", "Degraded"),
			},
			snapshot: "Unhealthy", minutes: []int{0, 30, 60}, states: []int32{0, 2, 2},
		},
		{
			name: "coalesces equal timestamps and gives the end-time snapshot precedence",
			transitions: []entityTransition{
				transition(60, "Unhealthy", "Degraded"),
				transition(30, "Degraded", "Unhealthy"),
				transition(30, "Healthy", "Degraded"),
				transition(0, "Unknown", "Healthy"),
			},
			snapshot: "Unhealthy", minutes: []int{0, 30, 60}, states: []int32{0, 2, 2},
		},
		{
			name:        "ends with the pinned snapshot rather than the last transition",
			transitions: []entityTransition{transition(15, "Healthy", "Degraded")},
			snapshot:    "Unknown", minutes: []int{0, 15, 60}, states: []int32{0, 1, 3},
		},
		{
			name:        "maps unrecognised states to Unknown",
			transitions: []entityTransition{transition(15, "Starting", "Stopping")},
			snapshot:    "Unrecognised", minutes: []int{0, 15, 60}, states: []int32{3, 3, 3},
		},
		{
			name: "normalises transition timestamps to UTC",
			transitions: []entityTransition{{
				OccurredAt: at(15).In(time.FixedZone("UTC+2", 2*60*60)), PreviousState: "Healthy", NewState: "Degraded",
			}},
			snapshot: "Degraded", minutes: []int{0, 15, 60}, states: []int32{0, 1, 1},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			original := slices.Clone(test.transitions)
			frames, err := buildHistoryFrames("history-A", []entityDefinition{testFrameEntity("entity-one", "Service")},
				map[string]string{"entity-one": test.snapshot}, map[string][]entityTransition{"entity-one": test.transitions},
				backend.TimeRange{From: at(0), To: at(60)})
			require.NoError(t, err)
			require.Equal(t, original, test.transitions)
			require.Len(t, frames, 1)
			frame := frames[0]
			require.Equal(t, "entity-one", frame.Name)
			require.Equal(t, "history-A", frame.RefID)
			require.Equal(t, []string{"time", "healthState"}, fieldNames(frame))
			require.Equal(t, data.FieldTypeTime, frame.Fields[0].Type())
			require.Equal(t, data.FieldTypeNullableInt32, frame.Fields[1].Type())
			require.Equal(t, data.FrameTypeTimeSeriesMulti, frame.Meta.Type)
			require.Equal(t, data.VisTypeGraph, frame.Meta.PreferredVisualization)
			require.Equal(t, "state-timeline", frame.Meta.PreferredVisualizationPluginID)
			require.Equal(t, len(test.minutes), frame.Rows())
			for i, minute := range test.minutes {
				require.Equal(t, at(minute), frame.Fields[0].At(i))
				require.Equal(t, &test.states[i], frame.Fields[1].At(i))
			}
			require.Equal(t, data.Labels{"entityName": "entity-one", "displayName": "Service"}, frame.Fields[1].Labels)
			require.Equal(t, "Service", frame.Fields[1].Config.DisplayNameFromDS)
			require.Equal(t, "stepAfter", frame.Fields[1].Config.Custom["lineInterpolation"])
			require.Equal(t, true, frame.Fields[1].Config.Custom["hideValues"])
			_, err = frame.MarshalArrow()
			require.NoError(t, err)
		})
	}
}

func TestBuildHistoryFramesNullableHealthStates(t *testing.T) {
	entities := []entityDefinition{{Name: "healthy-entity"}, {Name: "unknown-entity"}, {Name: "missing-entity"}}
	frames, err := buildHistoryFrames("A", entities,
		map[string]string{"healthy-entity": "Healthy", "unknown-entity": "Unknown"},
		map[string][]entityTransition{"healthy-entity": {}, "unknown-entity": {}, "missing-entity": {}},
		testQuery(true).TimeRange)
	require.NoError(t, err)
	require.Len(t, frames, 3)
	healthyValue, unknownValue := healthy, unknown
	expected := []*int32{&healthyValue, &unknownValue, nil}
	for i, frame := range frames {
		require.Equal(t, data.FieldTypeNullableInt32, frame.Fields[1].Type())
		require.Equal(t, 2, frame.Rows())
		for row := 0; row < frame.Rows(); row++ {
			require.Equal(t, expected[i], frame.Fields[1].At(row))
		}
		_, err := frame.MarshalArrow()
		require.NoError(t, err)
	}
}

func TestBuildHistoryFramesColorsForNativeVisualizations(t *testing.T) {
	frames, err := buildHistoryFrames("A", []entityDefinition{{Name: "entity-one"}},
		map[string]string{"entity-one": "Healthy"}, map[string][]entityTransition{"entity-one": {}}, testQuery(true).TimeRange)
	require.NoError(t, err)
	config := frames[0].Fields[1].Config
	require.Equal(t, data.ValueMappings{data.ValueMapper{
		"0": {Text: "Healthy", Color: "#73BF69", Index: 1},
		"1": {Text: "Degraded", Color: "#FADE2A", Index: 2},
		"2": {Text: "Unhealthy", Color: "#F2495C"},
		"3": {Text: "Unknown", Color: "#8E8E8E", Index: 3},
	}}, config.Mappings)
	require.Equal(t, "palette-classic", config.Color["mode"])
	require.Nil(t, config.Thresholds)
}

func TestBuildHistoryFramesKeepsEntityIdentity(t *testing.T) {
	entities := []entityDefinition{
		testFrameEntity("entity-one", "Service"),
		testFrameEntity("entity-two", "Service"),
		{Name: "entity-three"},
		testFrameEntity("entity-four", "Service"),
	}
	snapshots := map[string]string{"entity-one": "Healthy", "entity-two": "Unhealthy", "entity-three": "Unknown", "entity-four": "Degraded"}
	histories := map[string][]entityTransition{"entity-one": {}, "entity-two": {}, "entity-three": {}, "entity-four": {}}
	frames, err := buildHistoryFrames("A", entities, snapshots, histories, testQuery(true).TimeRange)
	require.NoError(t, err)
	require.Len(t, frames, 4)
	require.Len(t, frames[0].Meta.Notices, 1)
	require.Equal(t, data.NoticeSeverityInfo, frames[0].Meta.Notices[0].Severity)
	require.Contains(t, frames[0].Meta.Notices[0].Text, "timelines show entity health changes over the entire selected time range")
	for i, expectedLabel := range []string{"Service (entity-one)", "Service (entity-two)", "entity-three", "Service (entity-four)"} {
		require.Equal(t, entities[i].Name, frames[i].Name)
		require.Equal(t, entities[i].Name, frames[i].Fields[1].Labels["entityName"])
		require.Equal(t, entities[i].displayName(), frames[i].Fields[1].Labels["displayName"])
		require.Equal(t, expectedLabel, frames[i].Fields[1].Config.DisplayNameFromDS)
		require.Equal(t, 2, frames[i].Rows())
		if i > 0 {
			require.Empty(t, frames[i].Meta.Notices)
		}
	}
}

func TestBuildHistoryFramesDisambiguatesFallbackLabels(t *testing.T) {
	entities := []entityDefinition{testFrameEntity("entity-one", "entity-two"), {Name: "entity-two"}}
	snapshots := map[string]string{"entity-one": "Healthy", "entity-two": "Healthy"}
	histories := map[string][]entityTransition{"entity-one": {}, "entity-two": {}}
	frames, err := buildHistoryFrames("A", entities, snapshots, histories, testQuery(true).TimeRange)
	require.NoError(t, err)
	require.Len(t, frames, 2)
	for i, expectedLabel := range []string{"entity-two (entity-one)", "entity-two (entity-two)"} {
		require.Equal(t, expectedLabel, frames[i].Fields[1].Config.DisplayNameFromDS)
		require.Equal(t, entities[i].Name, frames[i].Fields[1].Labels["entityName"])
		require.Equal(t, entities[i].displayName(), frames[i].Fields[1].Labels["displayName"])
	}
}

func TestFrameBuildersRejectIncompleteHealthData(t *testing.T) {
	entity := entityDefinition{Name: "entity-one"}
	snapshots := map[string]string{"entity-one": ""}
	frames, err := buildGraphFrames("A", []entityDefinition{entity}, nil, snapshots, testQuery(false).TimeRange.To)
	require.ErrorContains(t, err, "end-time health snapshot")
	require.Nil(t, frames)
	frames, err = buildHistoryFrames("A", []entityDefinition{entity}, snapshots, nil, testQuery(true).TimeRange)
	require.ErrorContains(t, err, "end-time health snapshot")
	require.Nil(t, frames)
	for _, history := range []map[string][]entityTransition{
		nil,
		{"entity-one": {{PreviousState: "Healthy", NewState: "Degraded"}}},
		{"entity-one": {{OccurredAt: testQuery(true).TimeRange.From, NewState: "Degraded"}}},
		{"entity-one": {{OccurredAt: testQuery(true).TimeRange.From, PreviousState: "Healthy"}}},
	} {
		frames, err := buildHistoryFrames("A", []entityDefinition{entity}, map[string]string{"entity-one": "Healthy"}, history, testQuery(true).TimeRange)
		require.Error(t, err)
		require.Nil(t, frames)
	}
}

func testFrameEntity(name, displayName string) entityDefinition {
	return entityDefinition{
		Name: name,
		Properties: &struct {
			DisplayName string `json:"displayName"`
		}{DisplayName: displayName},
	}
}

func testFrameRelationship(id, parent, child string) relationshipDefinition {
	return relationshipDefinition{
		ID: id,
		Properties: struct {
			ParentEntityName string `json:"parentEntityName"`
			ChildEntityName  string `json:"childEntityName"`
		}{ParentEntityName: parent, ChildEntityName: child},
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
