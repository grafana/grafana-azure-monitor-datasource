//go:build azureintegration

package azuremonitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/grafana/grafana-azure-sdk-go/v2/azsettings"
	"github.com/grafana/grafana-plugin-sdk-go/backend"
	"github.com/grafana/grafana-plugin-sdk-go/backend/log"
	"github.com/grafana/grafana-plugin-sdk-go/config"
	"github.com/grafana/grafana-plugin-sdk-go/experimental/featuretoggles"
)

const currentUserHealthFixtureEnv = "AZMON_CURRENT_USER_HEALTH_FIXTURE"

var fixtureGUID = regexp.MustCompile(`(?i)^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)
var entraErrorCode = regexp.MustCompile(`\bAADSTS[0-9]+\b`)

type currentUserHealthFixture struct {
	TenantID       string `json:"tenantId"`
	ClientID       string `json:"clientId"`
	ClientSecret   string `json:"clientSecret"`
	SubscriptionID string `json:"subscriptionId"`
	IDToken        string `json:"idToken"`
	AccessToken    string `json:"accessToken"`
}

// This case covers the self-hosted, direct public-Azure OBO connection entry.
// The handler builds its user context from the forwarded headers, not from ctx.
func TestI1_Health(t *testing.T) {
	t.Run("pass/azure-obo-self-hosted-direct", func(t *testing.T) {
		path, configured := os.LookupEnv(currentUserHealthFixtureEnv)
		if !configured {
			t.Skipf("set %s to opt in to the live Azure health check", currentUserHealthFixtureEnv)
		}
		fixture, err := loadCurrentUserHealthFixture(path)
		if err != nil {
			t.Fatal(err)
		}

		// Production handlers may log raw Azure errors. Keep this case serial
		// and expose only the sanitized diagnostics below.
		oldLogger, oldNewLogger := backend.Logger, backend.NewLoggerWith
		backend.Logger = log.NewNullLogger()
		backend.NewLoggerWith = func(...any) log.Logger { return log.NewNullLogger() }
		t.Cleanup(func() { backend.Logger, backend.NewLoggerWith = oldLogger, oldNewLogger })

		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		ctx = config.WithGrafanaConfig(ctx, config.NewGrafanaCfg(map[string]string{
			featuretoggles.EnabledFeatures:                    "azureMonitorEnableUserAuth",
			azsettings.AzureCloud:                             azsettings.AzurePublic,
			azsettings.UserIdentityEnabled:                    "true",
			azsettings.UserIdentityFallbackCredentialsEnabled: "false",
			azsettings.UserIdentityClientAuthentication:       "client_secret_post",
			azsettings.UserIdentityClientID:                   fixture.ClientID,
			azsettings.UserIdentityClientSecret:               fixture.ClientSecret,
			azsettings.UserIdentityTokenURL:                   "https://login.microsoftonline.com/" + fixture.TenantID + "/oauth2/v2.0/token",
		}))

		jsonData, err := json.Marshal(map[string]any{
			"azureCredentials":    map[string]string{"authType": "currentuser"},
			"subscriptionId":      fixture.SubscriptionID,
			"oauthPassThru":       true,
			"disableGrafanaCache": true,
		})
		if err != nil {
			t.Fatal("could not encode current-user data source settings")
		}
		settings := backend.DataSourceInstanceSettings{
			ID: 1, UID: "current-user-health", Name: "Azure Monitor current-user health", JSONData: jsonData,
		}
		instance, err := NewDatasource(ctx, settings)
		if err != nil {
			t.Fatalf("could not initialize the current-user data source (%s)", sanitizedHealthCode(err.Error()))
		}
		ds := instance.(*DataSource)
		health, err := ds.CheckHealth(ctx, &backend.CheckHealthRequest{
			PluginContext: backend.PluginContext{
				User:                       &backend.User{Login: "azure-integration-user"},
				DataSourceInstanceSettings: &settings,
			},
			Headers: map[string]string{
				"X-ID-Token":    fixture.IDToken,
				"Authorization": "Bearer " + fixture.AccessToken,
			},
		})
		if err != nil {
			t.Fatalf("CheckHealth request failed (%s)", sanitizedHealthCode(err.Error()))
		}
		if health == nil {
			t.Fatal("CheckHealth returned no result")
		}
		if health.Status != backend.HealthStatusOk {
			// The result can contain raw downstream error text; do not print it.
			t.Fatalf("CheckHealth status = %v, want OK (%s)", health.Status, sanitizedHealthCode(string(health.JSONDetails)))
		}
	})
}

func loadCurrentUserHealthFixture(path string) (currentUserHealthFixture, error) {
	var fixture currentUserHealthFixture
	const maxSize = 64 << 10
	info, err := os.Lstat(path)
	if err != nil {
		return fixture, errors.New("cannot open the current-user health fixture")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 || info.Size() > maxSize {
		return fixture, errors.New("current-user health fixture must be a private regular file (0600) no larger than 64 KiB")
	}
	f, err := os.Open(path)
	if err != nil {
		return fixture, errors.New("cannot open the current-user health fixture")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || opened.Mode().Perm()&0o077 != 0 {
		return fixture, errors.New("current-user health fixture changed while opening it")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil || len(raw) > maxSize {
		return fixture, errors.New("could not read the current-user health fixture")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&fixture); err != nil || decoder.Decode(new(any)) != io.EOF {
		return currentUserHealthFixture{}, errors.New("invalid current-user health fixture JSON")
	}
	if !fixtureGUID.MatchString(fixture.TenantID) || !fixtureGUID.MatchString(fixture.ClientID) || !fixtureGUID.MatchString(fixture.SubscriptionID) {
		return currentUserHealthFixture{}, errors.New("tenantId, clientId and subscriptionId must be Azure GUIDs")
	}
	if strings.TrimSpace(fixture.ClientSecret) == "" || strings.TrimSpace(fixture.IDToken) == "" || strings.TrimSpace(fixture.AccessToken) == "" {
		return currentUserHealthFixture{}, errors.New("clientSecret, idToken and accessToken are required")
	}
	return fixture, nil
}

func sanitizedHealthCode(message string) string {
	if code := entraErrorCode.FindString(message); code != "" {
		return code
	}
	return "no Entra error code"
}
