# Changelog

## [13.3.0](https://github.com/grafana/grafana-azure-monitor-datasource/compare/v13.2.0...v13.3.0) (2026-12-24)


### 🎉 Features

* add Health Models node graphs and entity history timelines ([#218](https://github.com/grafana/grafana-azure-monitor-datasource/issues/218)) ([1dc0de3](https://github.com/grafana/grafana-azure-monitor-datasource/commit/1dc0de307fee8dda160ea4c06335c52b05381432))


### 🐛 Bug Fixes

* **deps:** build with Go 1.27.5 ([#221](https://github.com/grafana/grafana-azure-monitor-datasource/issues/221)) ([840c7c9](https://github.com/grafana/grafana-azure-monitor-datasource/commit/840c7c9adeb50af02b862040674eae7e83e6d33a))
* **featureflags:** read plugin flags from feature toggles on the static provider ([#227](https://github.com/grafana/grafana-azure-monitor-datasource/issues/227)) ([a668ae1](https://github.com/grafana/grafana-azure-monitor-datasource/commit/a668ae1fc8a882d0c5b92919d7f55c8c9057bfb9))
* **metrics:** use the batch API for queries saved with the resource's own namespace ([#229](https://github.com/grafana/grafana-azure-monitor-datasource/issues/229)) ([62c0536](https://github.com/grafana/grafana-azure-monitor-datasource/commit/62c05367f6d8e8676b114641798899fb4d930528))


### 🤖 Continuous Integration

* bump plugin-ci-workflows to v13.0.2 and the dev Go version to 1.27.5 ([#231](https://github.com/grafana/grafana-azure-monitor-datasource/issues/231)) ([83996d8](https://github.com/grafana/grafana-azure-monitor-datasource/commit/83996d8d0598e9e73db0901a4d80accf7c30c939))

## 13.2.0

- Add Health Models snapshot and history queries. This work is in progress and is not ready for use: it is hidden behind the `grafana-azure-monitor-datasource.health-models` feature flag, which is off by default, and may change before it is finished in [#186](https://github.com/grafana/grafana-azure-monitor-datasource/pull/186)
- Add subscription discovery for trace exemplars when no default subscription is configured. This is behind the `grafana-azure-monitor-datasource.exemplar-subscription-discovery` feature flag, which is off by default, in [#192](https://github.com/grafana/grafana-azure-monitor-datasource/pull/192)
- Follow Application Insights correlation `nextLink` pages instead of requesting the first page again, and stop after 100 pages or a repeated link in [#217](https://github.com/grafana/grafana-azure-monitor-datasource/pull/217)
- Return Azure's "not found" error for a missing resource, resource group, subscription or workspace for 65 seconds without a new request to Azure in [#189](https://github.com/grafana/grafana-azure-monitor-datasource/pull/189)
- Refresh feature flags in the background and keep stale answers for at most 10 minutes in [#203](https://github.com/grafana/grafana-azure-monitor-datasource/pull/203)
- Announce resource picker search and filter results to screen readers in [#202](https://github.com/grafana/grafana-azure-monitor-datasource/pull/202)
- Render the Logs cheat sheet card as a stock static Card and make "Use this query" a secondary button in [#222](https://github.com/grafana/grafana-azure-monitor-datasource/pull/222)
- Fix a security vulnerability in cross-spawn in [#206](https://github.com/grafana/grafana-azure-monitor-datasource/pull/206)
- Update backend dependencies, including grafana-azure-sdk-go v2.6.3 and grafana-plugin-sdk-go v0.303.3, in [#201](https://github.com/grafana/grafana-azure-monitor-datasource/pull/201) and [#214](https://github.com/grafana/grafana-azure-monitor-datasource/pull/214)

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
