## 13.2.0

- Add Health Models snapshot and history queries in dashboards and Explore in [#186](https://github.com/grafana/grafana-azure-monitor-datasource/pull/186)
- Add subscription discovery for trace exemplars when the data source has no default subscription, behind the `grafana-azure-monitor-datasource.exemplar-subscription-discovery` feature flag (off by default) in [#192](https://github.com/grafana/grafana-azure-monitor-datasource/pull/192)
- Follow Application Insights correlation `nextLink` pages instead of requesting the first page again, and stop after 100 pages or a repeated link in [#217](https://github.com/grafana/grafana-azure-monitor-datasource/pull/217)
- Return Azure's "not found" error for a missing resource, resource group, subscription or workspace for 65 seconds without a new request to Azure in [#189](https://github.com/grafana/grafana-azure-monitor-datasource/pull/189)
- Return the Entra ID error for an expired or invalid client secret, an unknown application or an unknown tenant for 60 seconds without a new token request, by updating grafana-azure-sdk-go to v2.6.3 in [#201](https://github.com/grafana/grafana-azure-monitor-datasource/pull/201)
- Fix screen readers not announcing the number of search and filter results in the resource picker in [#202](https://github.com/grafana/grafana-azure-monitor-datasource/pull/202)
- Refresh feature flags in the background and stop using a cached flag answer that is more than 10 minutes old in [#203](https://github.com/grafana/grafana-azure-monitor-datasource/pull/203)
- Show the Logs cheat sheet cards as static cards, so only the "Use this query" button looks clickable in [#222](https://github.com/grafana/grafana-azure-monitor-datasource/pull/222)
- Fix security vulnerabilities in dompurify, qs, serialize-javascript and websocket-driver in [#207](https://github.com/grafana/grafana-azure-monitor-datasource/pull/207)
- Fix a security vulnerability in cross-spawn in [#206](https://github.com/grafana/grafana-azure-monitor-datasource/pull/206)
- Update backend dependencies in [#214](https://github.com/grafana/grafana-azure-monitor-datasource/pull/214)

## 13.1.1

- Build the backend with Go 1.27.4 to fix TLS handshake timeouts with some firewalls.
- Stop sending Log Analytics, traces and trace exemplar queries to Azure while a 429 response's Retry-After time runs, and fail them at once with an error that names the limit in [#188](https://github.com/grafana/grafana-azure-monitor-datasource/pull/188)
- Fix the resource picker discarding typed Advanced values and searches when the query editor updates
- Fix invalid saved credentials, such as a missing tenant ID, counting as plugin errors instead of downstream errors
- Fix a security vulnerability in fast-uri in [#194](https://github.com/grafana/grafana-azure-monitor-datasource/pull/194)
- Update frontend dependencies in [#94](https://github.com/grafana/grafana-azure-monitor-datasource/pull/94)
- Update translations in [#171](https://github.com/grafana/grafana-azure-monitor-datasource/pull/171)

## 13.1.0

- Add support for workload identity credentials (tenant and client ID), and backend assertion support when workload identity is enabled in [#144](https://github.com/grafana/grafana-azure-monitor-datasource/pull/144)
- Add a Health Models query editor in [#166](https://github.com/grafana/grafana-azure-monitor-datasource/pull/166)
- Fix out-of-memory crashes when a Log Analytics time series result is too large for a wide frame, and return the table with a warning instead in [#172](https://github.com/grafana/grafana-azure-monitor-datasource/pull/172)
- Fix the Enable Batch API setting having no effect on metrics queries in [#181](https://github.com/grafana/grafana-azure-monitor-datasource/pull/181)
- Fix multi-resource metrics queries and the query editor failing with "not enabled for Cross Resource metrics" when the Batch API is off in [#182](https://github.com/grafana/grafana-azure-monitor-datasource/pull/182)
- Fix Save & test failing with a 409 after loading subscriptions in the config editor in [#137](https://github.com/grafana/grafana-azure-monitor-datasource/pull/137)
- Refresh the list of metrics resource types in [#165](https://github.com/grafana/grafana-azure-monitor-datasource/pull/165)
- Update backend dependencies in [#169](https://github.com/grafana/grafana-azure-monitor-datasource/pull/169)
- Fix backend requests (e.g. alert evaluation) not using fallback credentials when they are enabled and username assertion is on, by updating grafana-azure-sdk-go to v2.6.1 in [#185](https://github.com/grafana/grafana-azure-monitor-datasource/pull/185)

## 13.0.8

- Keep traces correlation requests on the configured host in [#161](https://github.com/grafana/grafana-azure-monitor-datasource/pull/161)
- Fix dimension filter values failing with 403 in [#148](https://github.com/grafana/grafana-azure-monitor-datasource/pull/148)
- Update dependencies

## 13.0.7

- Fix code editor syntax highlighter

## 13.0.6

- Update backend dependencies
- Fix a connection freeze between Grafana and the plugin under heavy query load by updating google.golang.org/grpc to v1.85.0 ([grpc/grpc-go#9330](https://github.com/grpc/grpc-go/issues/9330))

## 13.0.5

- Bump backend dependency

## 13.0.4

- Bump frontend dependency `brace-expansion` to address CVE-2026-102276 and CVE-2026-102278
- Add per-service timeouts for logs, metrics, and resource graph queries in [#109](https://github.com/grafana/grafana-azure-monitor-datasource/pull/109)
- Add support for the Auxiliary Logs tier in [#121](https://github.com/grafana/grafana-azure-monitor-datasource/pull/121)
- Download translations from Crowdin in [#125](https://github.com/grafana/grafana-azure-monitor-datasource/pull/125)
- Mark plugin errors as downstream errors in [#133](https://github.com/grafana/grafana-azure-monitor-datasource/pull/133)
- Use OpenFeature providers from `@grafana/runtime` in [#129](https://github.com/grafana/grafana-azure-monitor-datasource/pull/129)
- Resolve dependency security vulnerabilities in [#135](https://github.com/grafana/grafana-azure-monitor-datasource/pull/135)
- Chore: Sync new PRs from grafana/grafana in [#123](https://github.com/grafana/grafana-azure-monitor-datasource/pull/123)
- Update Go to 1.27.3 in [#140](https://github.com/grafana/grafana-azure-monitor-datasource/pull/140)

## 13.0.3

- Add Dimensions and Dimension Values template variable query types in [#118](https://github.com/grafana/grafana-azure-monitor-datasource/pull/118)
- Allowlist resource-proxy calls by method and path in [#120](https://github.com/grafana/grafana-azure-monitor-datasource/pull/120)
- Fix security vulnerabilities (CVE-2026-84375)

## 13.0.2

- Bump backend Go dependencies to address CVEs in [#100](https://github.com/grafana/grafana-azure-monitor-datasource/pull/100)
- Bump frontend dependencies (`terser-webpack-plugin`, `fast-uri`) to address CVEs in [#117](https://github.com/grafana/grafana-azure-monitor-datasource/pull/117)

## 13.0.1

- Initial release of the Azure Monitor data source as an external data source.
