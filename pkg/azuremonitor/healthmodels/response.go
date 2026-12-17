package healthmodels

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/data"
)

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

const (
	healthy   int32 = 0
	degraded  int32 = 1
	unhealthy int32 = 2
	unknown   int32 = 3
)

var healthStateText = []string{"Healthy", "Degraded", "Unhealthy", "Unknown"}
var healthStateColor = []string{"#73BF69", "#FADE2A", "#F2495C", "#8E8E8E"}
var healthStateLegendOrder = []int32{unhealthy, healthy, degraded, unknown}

// Shared wording remains correct when Grafana deduplicates mixed-query notices by severity.
const timeRangeExplanation = "Azure Monitor Health Models snapshots show entity health at the end of the selected time range; " +
	"timelines show entity health changes over the entire selected time range."

func healthStateIndex(state string) int32 {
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

func buildGraphFrames(refID string, entities []entityDefinition, relationships []relationshipDefinition, snapshots map[string]string, timestamp time.Time) (data.Frames, error) {
	formattedTimestamp := timestamp.UTC().Format(time.RFC3339Nano)
	nodes := data.NewFrame("nodes",
		data.NewField("id", nil, []string{}),
		data.NewField("title", nil, []string{}),
		data.NewField("subtitle", nil, []string{}),
		data.NewField("mainstat", nil, []string{}),
	)
	nodes.Fields[3].Config = &data.FieldConfig{
		DisplayName: "Snapshot at " + formattedTimestamp,
	}
	for _, state := range healthStateLegendOrder {
		field := data.NewField("arc__"+strings.ToLower(healthStateText[state]), nil, []float64{})
		field.Config = &data.FieldConfig{
			DisplayName: healthStateText[state],
			Color:       map[string]any{"mode": "fixed", "fixedColor": healthStateColor[state]},
		}
		nodes.Fields = append(nodes.Fields, field)
	}
	snapshotTime := data.NewField("detail__snapshotTime", nil, []string{})
	snapshotTime.Config = &data.FieldConfig{DisplayName: "Snapshot time (range end)"}
	nodes.Fields = append(nodes.Fields, snapshotTime)
	nodes.RefID = refID
	nodes.Meta = &data.FrameMeta{PreferredVisualization: data.VisTypeNodeGraph}
	nodes.AppendNotices(data.Notice{Severity: data.NoticeSeverityInfo, Text: timeRangeExplanation})
	ids := make(map[string]bool, len(entities))
	for _, entity := range entities {
		state, hasSnapshot := snapshots[entity.Name]
		if hasSnapshot && state == "" {
			return nil, fmt.Errorf("entity %q has an empty end-time health snapshot", entity.Name)
		}
		title := entity.displayName()
		if title == "" {
			title = entity.Name
		}
		ids[entity.Name] = true
		row := make([]any, 0, len(nodes.Fields))
		row = append(row, entity.Name, title, "", state)
		stateIndex := healthStateIndex(state)
		for _, section := range healthStateLegendOrder {
			value := 0.0
			if hasSnapshot && stateIndex == section {
				value = 1
			}
			row = append(row, value)
		}
		row = append(row, formattedTimestamp)
		nodes.AppendRow(row...)
	}

	edges := data.NewFrame("edges",
		data.NewField("id", nil, []string{}),
		data.NewField("source", nil, []string{}),
		data.NewField("target", nil, []string{}),
	)
	edges.RefID = refID
	edges.Meta = &data.FrameMeta{PreferredVisualization: data.VisTypeNodeGraph}
	for _, relationship := range relationships {
		parent, child := relationship.Properties.ParentEntityName, relationship.Properties.ChildEntityName
		if ids[parent] && ids[child] {
			edges.AppendRow(relationship.ID, parent, child)
		}
	}
	return data.Frames{nodes, edges}, nil
}

func buildHistoryFrames(refID string, entities []entityDefinition, snapshots map[string]string, histories map[string][]entityTransition, timeRange backend.TimeRange) (data.Frames, error) {
	if timeRange.From.IsZero() || timeRange.To.IsZero() || !timeRange.From.Before(timeRange.To) {
		return nil, fmt.Errorf("history requires a range start before the range end")
	}
	labels := historyDisplayNames(entities)
	frames := make(data.Frames, 0, len(entities))
	for i, entity := range entities {
		state, hasSnapshot := snapshots[entity.Name]
		if hasSnapshot && state == "" {
			return nil, fmt.Errorf("entity %q has an empty end-time health snapshot", entity.Name)
		}
		history, hasHistory := histories[entity.Name]
		if !hasHistory {
			return nil, fmt.Errorf("entity %q is missing its transition history", entity.Name)
		}
		transitions := slices.Clone(history)
		// Reverse the API's newest-first order so equal timestamps remain chronological.
		slices.Reverse(transitions)
		for _, transition := range transitions {
			if transition.OccurredAt.IsZero() || transition.PreviousState == "" || transition.NewState == "" {
				return nil, fmt.Errorf("entity %q has an invalid health transition", entity.Name)
			}
		}
		sort.SliceStable(transitions, func(i, j int) bool {
			return transitions[i].OccurredAt.Before(transitions[j].OccurredAt)
		})

		inRange := make([]entityTransition, 0, len(transitions))
		for _, transition := range transitions {
			if !transition.OccurredAt.Before(timeRange.From) && !transition.OccurredAt.After(timeRange.To) {
				inRange = append(inRange, transition)
			}
		}
		initialState := state
		if len(inRange) > 0 {
			initialState = inRange[0].PreviousState
			if !hasSnapshot {
				state = inRange[len(inRange)-1].NewState
			}
		}
		timestamps := []time.Time{timeRange.From.UTC()}
		states := []string{initialState}
		appendSample := func(timestamp time.Time, healthState string) {
			if timestamps[len(timestamps)-1].Equal(timestamp) {
				states[len(states)-1] = healthState
				return
			}
			timestamps = append(timestamps, timestamp.UTC())
			states = append(states, healthState)
		}
		for _, transition := range inRange {
			appendSample(transition.OccurredAt, transition.NewState)
		}
		// When available, the pinned snapshot overrides even a transition at the range end.
		appendSample(timeRange.To, state)

		displayName := entity.displayName()
		var values any
		if initialState == "" {
			// Empty histories without a snapshot have no known health state.
			values = make([]*float64, len(states))
		} else {
			indices := make([]int32, len(states))
			for i, state := range states {
				indices[i] = healthStateIndex(state)
			}
			values = indices
		}
		health := data.NewField("healthState", data.Labels{"entityName": entity.Name, "displayName": displayName}, values)
		health.Config = healthStateFieldConfig(labels[i])
		frame := data.NewFrame(entity.Name, data.NewField("time", nil, timestamps), health)
		frame.RefID = refID
		frame.Meta = &data.FrameMeta{
			Type:                           data.FrameTypeTimeSeriesMulti,
			PreferredVisualization:         data.VisTypeGraph,
			PreferredVisualizationPluginID: "state-timeline",
		}
		frames = append(frames, frame)
	}
	if len(frames) > 0 {
		// Avoid repeating the same panel notice in every entity frame.
		frames[0].AppendNotices(data.Notice{Severity: data.NoticeSeverityInfo, Text: timeRangeExplanation})
	}
	return frames, nil
}

func historyDisplayNames(entities []entityDefinition) []string {
	labels := make([]string, len(entities))
	counts := make(map[string]int, len(entities))
	for i, entity := range entities {
		label := entity.displayName()
		if label == "" {
			label = entity.Name
		}
		labels[i] = label
		counts[label]++
	}
	used := make(map[string]bool, len(entities))
	for label, count := range counts {
		if count == 1 {
			used[label] = true
		}
	}
	for i, label := range labels {
		if counts[label] == 1 {
			continue
		}
		candidate := fmt.Sprintf("%s (%s)", label, entities[i].Name)
		for suffix := 2; used[candidate]; suffix++ {
			candidate = fmt.Sprintf("%s (%s, %d)", label, entities[i].Name, suffix)
		}
		labels[i] = candidate
		used[candidate] = true
	}
	return labels
}

func healthStateFieldConfig(label string) *data.FieldConfig {
	mappings := make(data.ValueMapper, len(healthStateText))
	for rank, state := range healthStateLegendOrder {
		mappings[strconv.Itoa(int(state))] = data.ValueMappingResult{Text: healthStateText[state], Color: healthStateColor[state], Index: rank}
	}
	return &data.FieldConfig{
		DisplayNameFromDS: label,
		Mappings:          data.ValueMappings{mappings},
		Color:             map[string]any{"mode": "palette-classic"},
		Custom: map[string]any{
			"lineInterpolation": "stepAfter",
			"hideValues":        true,
		},
	}
}

const (
	maxEntityErrorExamples  = 3
	maxEntityErrorTextBytes = 512
)

func entityResultsNotice(operation string, results []entityResult, requireSuccess bool) (*data.Notice, error) {
	err := entityResultsError(operation, results)
	if err == nil {
		return nil, nil
	}
	successes := 0
	for _, result := range results {
		if result.Error == "" {
			successes++
			continue
		}
		if !result.FetchFailure || result.ErrorSource != backend.ErrorSourceDownstream {
			return nil, err
		}
	}
	if requireSuccess && successes == 0 {
		return nil, err
	}
	return &data.Notice{Severity: data.NoticeSeverityError, Text: err.Error()}, nil
}

func entityResultsError(operation string, results []entityResult) error {
	failures := make([]string, 0, maxEntityErrorExamples+1)
	failureCount := 0
	pluginError := false
	for _, result := range results {
		if result.Error == "" {
			continue
		}
		failureCount++
		pluginError = pluginError || result.ErrorSource != backend.ErrorSourceDownstream
		if len(failures) < maxEntityErrorExamples {
			failures = append(failures, fmt.Sprintf("%s: %s", truncateEntityErrorText(result.EntityName), truncateEntityErrorText(result.Error)))
		}
	}
	if failureCount == 0 {
		return nil
	}
	if failureCount > len(failures) {
		failures = append(failures, fmt.Sprintf("%d additional entity errors omitted", failureCount-len(failures)))
	}
	err := fmt.Errorf("querying Azure Monitor Health Models: %s failed for %d of %d entities: %s", operation, failureCount, len(results), strings.Join(failures, "; "))
	if pluginError {
		return backend.PluginError(err)
	}
	return backend.DownstreamError(err)
}

func truncateEntityErrorText(text string) string {
	if len(text) <= maxEntityErrorTextBytes {
		return text
	}
	end := maxEntityErrorTextBytes - len("...")
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "..."
}
