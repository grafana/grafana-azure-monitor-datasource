# Local Entra regression (#2597)

**Live gate: closed until IAM and the data source owners approve the dedicated non-production tenant, app, user, control principal and fixtures.** This is a manual, headed test; no unattended login, CI credentials, shared Cloud run, I1 claim or L2 scorecard credit. Do not relax MFA or Conditional Access. Do not substitute the nightly service principal for the control or the user.

## Candidate and fixtures

- Build in a separate checkout of [Monitor PR #173](https://github.com/grafana/grafana-azure-monitor-datasource/pull/173) (`refs/pull/173/head`, reviewed head `b36b22e8212883092773ee410d640d2624f02360`). From that checkout run `npm ci`, `npm run build`, then `mage -v buildAll`. Keep this checkout on main; point `ENTRA_PLUGIN_DIST` at the candidate's absolute `dist` path. PR #173 currently pins `v2.6.4-0.20261216154516-41579ca8df39`; record the actual revision used, not just the PR number.
- To test the in-progress Monitor changes instead, use a temporary `go.work` **outside** the repo with both the Monitor and `grafana-azure-sdk-go/v2` checkouts (`go work init /abs/monitor /abs/sdk` from the temp directory). Build from the Monitor checkout with `GOWORK=/abs/temp/go.work mage -v buildAll`. For a local Linux-only rebuild on the same architecture as Docker, use `arch=$(go env GOARCH)` then `GOWORK=/abs/temp/go.work CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -tags arrow_json_stdlib -o "dist/gpx_grafana-azure-monitor-datasource_linux_$arch" ./pkg`. Check `go list -m -json github.com/grafana/grafana-azure-sdk-go/v2` with the same `GOWORK` and record the SDK source revision. Do not edit `go.mod` or commit a workspace override. Repeat release evidence with the catalog candidate and published SDK pin.
- Approve a tenant-specific Entra **Web** redirect of `http://localhost:3300/login/azuread`, authorization code + PKCE, and implicit/hybrid access and ID token issuance **off**. The app must accept its own `<client-id>/.default` scope and have consent for the downstream delegated APIs; the login app and OBO client must match. Before fault testing, confirm IAM's approved acquisition path produces an app-audience access token using a fresh login without saving tokens or token claims. Require Entra app assignment for only the approved user or test group; tenant membership alone would also allow access to the Metrics control. The Grafana config enables current-user forwarding and refresh tokens and disables fallback. The control is a separate app registration with access to the same Metrics fixture.
- Give the user access to the fixture subscription and ARM Resource Graph, the Metrics resource and the Logs workspace. Export these **non-secret** values from the approved fixture inventory:

  | Variables                                                                                            | Values                                                                                                                                                               |
  | ---------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
  | `ENTRA_TENANT_ID`, `ENTRA_CLIENT_ID`                                                                 | Login/OBO app tenant and client IDs                                                                                                                                  |
  | `ENTRA_CONTROL_TENANT_ID`, `ENTRA_CONTROL_CLIENT_ID`                                                 | Independent Metrics control app                                                                                                                                      |
  | `ENTRA_SUBSCRIPTION_ID`, `ENTRA_METRICS_RESOURCE_ID`                                                 | Fixture subscription and top-level ARM resource; use the exact ID casing returned by Resource Graph                                                                  |
  | `ENTRA_METRICS_NAME`, `ENTRA_METRICS_FIELD`, `ENTRA_METRICS_AGGREGATION`, `ENTRA_METRICS_TIME_GRAIN` | API metric name, expected localized numeric field name (Grafana uses English here), supported aggregation and ISO 8601 period (e.g. `PT1M` if supported)             |
  | `ENTRA_FROM_UTC`, `ENTRA_TO_UTC`                                                                     | Fixed ISO UTC window with real numeric samples and the fixture log row, within retention                                                                             |
  | `ENTRA_LOGS_WORKSPACE_ID`, `ENTRA_LOGS_QUERY`, `ENTRA_LOGS_MARKER`                                   | Workspace ARM resource ID, KQL that reads the fixture table and projects a string `TestMarker`, and its separately known exact value (not a synthetic `print` query) |
  | `ENTRA_GRAFANA_IMAGE`                                                                                | Optional approved Grafana image/tag or digest; defaults to `grafana/grafana-enterprise:12.4.0`                                                                       |

## Run locally after approval

Use a trusted Linux desktop with a local Docker daemon and the Playwright Chromium installed (`npx --no-install playwright install chromium`). Do not use a remote daemon, an existing browser profile, shell tracing, network capture, or a terminal/session recorder. Use a private tmpfs without disk-backed swap. From the repo root in Bash:

```bash
set +x
unset CI DEBUG PWDEBUG NODE_DEBUG PW_TEST_CONNECT_WS_ENDPOINT
umask 077
export TMPDIR="$(mktemp -d /dev/shm/azure-monitor-entra.XXXXXX)"
export ENTRA_SECRET_DIR="$TMPDIR"
export ENTRA_DOCKER_USER="$(id -u):$(id -g)"
export ENTRA_PLUGIN_DIST=/absolute/path/to/candidate/dist
export ENTRA_E2E_LIVE=1
compose() { docker compose --env-file /dev/null -f docker-compose.entra.yaml "$@"; }

read -rsp 'Entra OAuth app secret: ' secret; printf '\n'
printf '%s' "$secret" > "$ENTRA_SECRET_DIR/oauth-client-secret"; unset secret
read -rsp 'Metrics control app secret: ' secret; printf '\n'
printf '%s' "$secret" > "$ENTRA_SECRET_DIR/control-client-secret"; unset secret

compose config --quiet
compose up -d
# See startup status without enabling Grafana diagnostic logging:
curl -fsS -o /dev/null http://localhost:3300/api/health
npx --no-install playwright test -c playwright.entra.config.ts
```

When prompted, select **Sign in with Entra ID** in the test browser and finish sign-in/MFA yourself. The test waits for the authenticated Grafana UI, then makes the normal Explore requests in that session. No saved browser state, screenshots, video, traces or authenticated failure snapshots. The standalone Compose service binds loopback, uses RAM-backed Grafana state, disables the Docker log driver and mounts only the candidate plugin, dedicated provisioning and temporary secret files. Never copy the temp directory or dump response bodies or container/Chrome state. Finish with `compose down --volumes`, remove the private tmpfs directory (`rm -rf -- "$TMPDIR"`), and unset the opt-in and temp/secret variables.

## Fixed → broken → restored

1. Record `git status --porcelain` in the Monitor and SDK worktrees and the exact plugin/SDK revisions and Grafana image digest. Verify the loaded plugin version at `/api/plugins/grafana-azure-monitor-datasource/settings` in the signed-in browser against the candidate `dist/plugin.json` (record only the version). Check the mounted Linux binary matches the build; version alone does not distinguish the fault binary. With the fixed SDK, expect the app control, Metrics, Logs and resource picker to pass.
2. In the isolated SDK checkout, revert **only** the assertion-selection behavior to the pre-fix behavior; do not change the test, datasource config, fixture, tenant or frontend. Rebuild the Monitor backend. `compose down --volumes` and `compose up -d` with the rebuilt binary, then start a fresh Playwright run and sign in again. The app control must execute and pass against that **same** backend first. The current-user Metrics step must fail with `AADSTS240002`, not at sign-in, during setup or at a response timeout. The test stops on the first failure; Logs and picker are not credited as individually fault-checked. A different error or a still-green run is not a caught fault.
3. Restore the fixed SDK source and binary, check both worktrees against the initial status, recreate the Compose service again and repeat green in a new browser session. Keep zero retries. Record only revisions, fixture/case IDs, step outcomes, sanitized error codes and the number of faults caught. No `test.fail()` markers. While tenant access is pending, fault score is **not run**, not zero failures or a pass.

Offline discovery: `npx --no-install playwright test --list` and `npx --no-install playwright test -c playwright.entra.config.ts --list`. Only the latter should list `currentUser.spec.ts`, and it should not list an auth setup project.
