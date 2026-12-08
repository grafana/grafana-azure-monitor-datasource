package healthmodels

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

type Entity struct {
	Name        string
	DisplayName string
}

type Relationship struct {
	ID     string
	Source string
	Target string
}

type Transition struct {
	PreviousState string
	NewState      string
	OccurredAt    time.Time
}

const (
	healthy   data.EnumItemIndex = 0
	degraded  data.EnumItemIndex = 1
	unhealthy data.EnumItemIndex = 2
	unknown   data.EnumItemIndex = 3
)

var healthStateText = []string{"Healthy", "Degraded", "Unhealthy", "Unknown"}
var healthStateColor = []string{"#73BF69", "#FADE2A", "#F2495C", "#8E8E8E"}

func healthStateIndex(state string) data.EnumItemIndex {
	switch state {
	case "Healthy":
		return healthy
	case "Degraded":
		return degraded
	case "Unhealthy":
		return unhealthy
	default:
		return unknown
	}
}

func buildGraphFrames(refID string, entities []Entity, relationships []Relationship, snapshots map[string]string) (data.Frames, error) {
	nodes := data.NewFrame("nodes",
		data.NewField("id", nil, []string{}),
		data.NewField("title", nil, []string{}),
		data.NewField("subtitle", nil, []string{}),
		data.NewField("mainstat", nil, []string{}),
		data.NewField("color", nil, []string{}),
	)
	nodes.RefID = refID
	nodes.Meta = &data.FrameMeta{PreferredVisualization: data.VisTypeNodeGraph}
	nodes.Fields[4].Config = &data.FieldConfig{Color: map[string]any{"mode": "fixed"}}
	ids := make(map[string]bool, len(entities))
	for _, entity := range entities {
		state, ok := snapshots[entity.Name]
		if !ok || state == "" {
			return nil, fmt.Errorf("entity %q is missing its end-time health snapshot", entity.Name)
		}
		title := entity.DisplayName
		if title == "" {
			title = entity.Name
		}
		ids[entity.Name] = true
		nodes.AppendRow(entity.Name, title, state, state, healthStateColor[healthStateIndex(state)])
	}

	edges := data.NewFrame("edges",
		data.NewField("id", nil, []string{}),
		data.NewField("source", nil, []string{}),
		data.NewField("target", nil, []string{}),
	)
	edges.RefID = refID
	edges.Meta = &data.FrameMeta{PreferredVisualization: data.VisTypeNodeGraph}
	for _, relationship := range relationships {
		if ids[relationship.Source] && ids[relationship.Target] {
			edges.AppendRow(relationship.ID, relationship.Source, relationship.Target)
		}
	}
	return data.Frames{nodes, edges}, nil
}

func buildHistoryFrames(refID string, entities []Entity, snapshots map[string]string, histories map[string][]Transition, timeRange backend.TimeRange) (data.Frames, error) {
	if timeRange.From.IsZero() || timeRange.To.IsZero() || !timeRange.From.Before(timeRange.To) {
		return nil, fmt.Errorf("history requires a range start before the range end")
	}
	frames := make(data.Frames, 0, len(entities))
	for _, entity := range entities {
		state, ok := snapshots[entity.Name]
		if !ok || state == "" {
			return nil, fmt.Errorf("entity %q is missing its end-time health snapshot", entity.Name)
		}
		history, ok := histories[entity.Name]
		if !ok {
			return nil, fmt.Errorf("entity %q is missing its transition history", entity.Name)
		}
		transitions := slices.Clone(history)
		for _, transition := range transitions {
			if transition.OccurredAt.IsZero() || transition.PreviousState == "" || transition.NewState == "" {
				return nil, fmt.Errorf("entity %q has an invalid health transition", entity.Name)
			}
		}
		sort.SliceStable(transitions, func(i, j int) bool {
			return transitions[i].OccurredAt.Before(transitions[j].OccurredAt)
		})

		inRange := make([]Transition, 0, len(transitions))
		for _, transition := range transitions {
			if !transition.OccurredAt.Before(timeRange.From) && !transition.OccurredAt.After(timeRange.To) {
				inRange = append(inRange, transition)
			}
		}
		initialState := state
		if len(inRange) > 0 {
			initialState = inRange[0].PreviousState
		}
		timestamps := []time.Time{timeRange.From.UTC()}
		values := []data.EnumItemIndex{healthStateIndex(initialState)}
		appendSample := func(timestamp time.Time, healthState string) {
			value := healthStateIndex(healthState)
			if timestamps[len(timestamps)-1].Equal(timestamp) {
				values[len(values)-1] = value
				return
			}
			timestamps = append(timestamps, timestamp.UTC())
			values = append(values, value)
		}
		for _, transition := range inRange {
			appendSample(transition.OccurredAt, transition.NewState)
		}
		// The pinned snapshot is authoritative, including a transition exactly at the range end.
		appendSample(timeRange.To, state)

		label := entity.Name
		if entity.DisplayName != "" && entity.DisplayName != entity.Name {
			label = fmt.Sprintf("%s (%s)", entity.DisplayName, entity.Name)
		}
		health := data.NewField("healthState", data.Labels{"entityName": entity.Name, "displayName": entity.DisplayName}, values)
		health.Config = &data.FieldConfig{
			DisplayNameFromDS: label,
			TypeConfig: &data.FieldTypeConfig{Enum: &data.EnumFieldConfig{
				Text: slices.Clone(healthStateText), Color: slices.Clone(healthStateColor),
			}},
			Custom: map[string]any{"lineInterpolation": "stepAfter"},
		}
		frame := data.NewFrame(entity.Name, data.NewField("time", nil, timestamps), health)
		frame.RefID = refID
		frame.Meta = &data.FrameMeta{Type: data.FrameTypeTimeSeriesMulti, PreferredVisualization: data.VisTypeGraph}
		frames = append(frames, frame)
	}
	return frames, nil
}
