package healthmodels

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/grafana/grafana-plugin-sdk-go/backend"
)

type entityResult struct {
	EntityName   string
	Snapshot     entitySnapshot
	Transitions  []entityTransition
	Error        string
	ErrorSource  backend.ErrorSource
	FetchFailure bool
}

type entitySnapshot struct {
	EntityName  string `json:"entityName"`
	HealthState string `json:"healthState"`
}

type entityTransition struct {
	PreviousState string    `json:"previousState"`
	NewState      string    `json:"newState"`
	OccurredAt    time.Time `json:"occurredAt"`
}

func readEntitySnapshot(ctx context.Context, client *http.Client, endpoint *url.URL, name string, timestamp time.Time) entityResult {
	params := url.Values{"api-version": {DataPlaneAPIVersion}, "timestamp": {timestamp.UTC().Format(time.RFC3339Nano)}}
	target, err := requestURL(endpoint.String(), "/api/entities/"+name, params)
	if err != nil {
		return entityFailure(name, err)
	}
	var snapshot entitySnapshot
	if err := getJSON(ctx, client, target, &snapshot); err != nil {
		return entityFailure(name, err)
	}
	if snapshot.EntityName != name || snapshot.HealthState == "" {
		return entityFailure(name, fmt.Errorf("the snapshot is missing its expected entityName or healthState"))
	}
	return entityResult{EntityName: name, Snapshot: snapshot}
}

func readEntityHistory(ctx context.Context, client *http.Client, endpoint *url.URL, name string, timeRange backend.TimeRange) entityResult {
	params := url.Values{
		"api-version": {DataPlaneAPIVersion},
		"startAt":     {timeRange.From.UTC().Format(time.RFC3339Nano)},
		"endAt":       {timeRange.To.UTC().Format(time.RFC3339Nano)},
	}
	target, err := requestURL(endpoint.String(), "/api/entities/"+name+"/transitions", params)
	if err != nil {
		return entityFailure(name, err)
	}
	transitions, err := getPages(ctx, client, target)
	if err != nil {
		return entityFailure(name, err)
	}
	result := entityResult{EntityName: name}
	for _, raw := range transitions {
		var transition entityTransition
		if err := json.Unmarshal(raw, &transition); err != nil {
			return entityFailure(name, backend.PluginError(fmt.Errorf("decode Health Models transition: %w", err)))
		}
		if transition.PreviousState == "" || transition.NewState == "" || transition.OccurredAt.IsZero() {
			return entityFailure(name, fmt.Errorf("the Health Models history contains a malformed transition"))
		}
		result.Transitions = append(result.Transitions, transition)
	}
	return result
}

func entityFailure(name string, err error) entityResult {
	var fetchErr fetchError
	return entityResult{
		EntityName:   name,
		Error:        err.Error(),
		ErrorSource:  backend.ErrorResponseWithErrorSource(err).ErrorSource,
		FetchFailure: errors.As(err, &fetchErr),
	}
}
