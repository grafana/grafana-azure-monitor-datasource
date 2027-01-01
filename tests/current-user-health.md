# Live current-user health check (I1)

This test calls Azure Monitor's real `CheckHealth` handler with the same `Authorization` and `X-ID-Token` headers Grafana forwards from a signed-in user. It tests the self-hosted, direct, public-Azure connection with no service-credential fallback. It does not replace the browser test for Grafana's forwarding behavior.

Use only an approved non-production app and user. Sign in freshly with the Grafana app's `<client-id>/.default` scope and implicit/hybrid grant disabled. The access token must target this same app; provide the ID token from the same sign-in. The app must have delegated consent for ARM and Log Analytics; the user must be able to list subscriptions and workspaces, query `AzureActivity` on the first workspace listed in the fixture subscription, and query Resource Graph. Use a plugin build that includes the [SDK assertion fix](https://github.com/grafana/grafana-azure-sdk-go/pull/358) for the passing run.

Supply these fields through an approved secret store in a private JSON file outside the repository (`0600`):

| Field                                  | Value                                                                       |
| -------------------------------------- | --------------------------------------------------------------------------- |
| `tenantId`, `clientId`, `clientSecret` | Test tenant and confidential Grafana app registration                       |
| `subscriptionId`                       | Subscription with the fixture resources and permissions above               |
| `idToken`, `accessToken`               | Fresh, real assertions from one approved user sign-in (no `Bearer ` prefix) |

```sh
AZMON_CURRENT_USER_HEALTH_FIXTURE=/private/path/to/fixture.json \
  go test -tags=azureintegration -count=1 -v ./pkg/azuremonitor \
  -run '^TestI1_Health$/^pass$/^azure-obo-self-hosted-direct$'
```

Without the variable the case skips for developers; an explicitly set empty or invalid fixture fails. Do not publish the input file, raw request or response bodies, or login artifacts. Remove the short-lived file after use. The failure output reports only a status and, when present, the Entra error code.

An opt-in local run is not I1 scorecard evidence. Before enabling the trusted default-branch integration job, confirm the census entry ID, IAM-approved sign-in/fixture acquisition, Vault paths and credential owners. In that job require the fixture before invoking Go, and require the named case to run and pass (not skip). Until then this matrix case remains pending or needs a case-specific approved waiver.
