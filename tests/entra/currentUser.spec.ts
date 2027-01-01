import { expect, ExplorePage, test } from '@grafana/plugin-e2e';
import type { Page, Request, Response } from '@playwright/test';
import { statSync, statfsSync } from 'node:fs';
import { isAbsolute } from 'node:path';

import { AzureQueryType, LogsEditorMode, ResultFormat, type AzureMonitorQuery } from '../../src/dataquery';
import { components } from '../../src/e2e/selectors';

const pluginId = 'grafana-azure-monitor-datasource';
const origin = 'http://localhost:3300';
const refId = 'A';
const controlName = 'Azure Monitor Entra app control';
const provisionedFile = 'azure-monitor.yaml';
const queryPath = /^\/api\/ds\/query$|^\/apis\/[^/]+\/v0alpha1\/namespaces\/[^/]+\/query$/;
const pickerPath = '/resources/resourcegraph/providers/Microsoft.ResourceGraph/resources';
const { resourcePicker } = components.queryEditor;

class SafeFailure extends Error {}

function required(name: string): string {
  const value = process.env[name]?.trim();
  if (!value) {
    throw new SafeFailure(`Set ${name} before running the Entra lane`);
  }
  return value;
}

test.beforeAll(() => {
  if (process.env.ENTRA_E2E_LIVE !== '1' || process.env.CI) {
    throw new SafeFailure('Live Entra is local only; set ENTRA_E2E_LIVE=1 after tenant approval');
  }
  if (process.env.DEBUG || process.env.PWDEBUG || process.env.NODE_DEBUG || process.env.PW_TEST_CONNECT_WS_ENDPOINT) {
    throw new SafeFailure('Unset debug and remote-browser overrides before running the Entra lane');
  }
  const tmp = required('TMPDIR');
  // Browser profiles and even sanitized Playwright failure reports must stay off disk.
  if (!isAbsolute(tmp) || (statSync(tmp).mode & 0o777) !== 0o700 || statfsSync(tmp).type !== 0x01021994) {
    throw new SafeFailure('TMPDIR must be a private (0700) Linux tmpfs directory');
  }
});

interface Frame {
  schema?: { fields?: Array<{ name?: string; type?: string; labels?: { resourceName?: string } }> };
  data?: { values?: unknown[][] };
}

type QueryResult = { error?: string; status?: number; frames?: Frame[] };
type GrafanaBody = {
  results?: Record<string, QueryResult>;
  data?: Array<{ id?: string; name?: string; subscriptionId?: string; subscriptionName?: string }>;
  error?: unknown;
};

async function waitForGrafana(
  page: Page,
  matches: (path: string, request: Request) => boolean,
  isQuery = false
): Promise<GrafanaBody> {
  let text = '';
  let response: Response;
  try {
    response = await page.waitForResponse(
      async (candidate) => {
        const url = new URL(candidate.url());
        const request = candidate.request();
        if (url.origin !== origin || request.method() !== 'POST' || !matches(url.pathname, request)) {
          return false;
        }
        // Capture even 4xx/5xx responses before Chromium can evict the body.
        text = await candidate.text().catch(() => '');
        return true;
      },
      { timeout: 45_000 }
    );
  } catch {
    throw new SafeFailure('GRAFANA_RESPONSE_TIMEOUT');
  }
  const body = parseJSON<GrafanaBody>(text);
  const result = isQuery ? body?.results?.[refId] : undefined;
  const status = result?.status && result.status >= 400 ? result.status : response.status();
  const aadsts = text.match(/\bAADSTS\d{5,8}\b/)?.[0];
  if (aadsts || !response.ok() || status >= 400 || result?.error || body?.error) {
    throw new SafeFailure(aadsts ?? (!response.ok() || status >= 400 ? `HTTP_${status}` : 'GRAFANA_RESULT_ERROR'));
  }
  if (!body || (isQuery && !result)) {
    throw new SafeFailure('UNEXPECTED_GRAFANA_RESPONSE');
  }
  return body;
}

function parseJSON<T>(text: string | null): T | undefined {
  try {
    return text ? JSON.parse(text) : undefined;
  } catch {
    return undefined;
  }
}

// Never send a Playwright call log, Azure response body, identity or fixture value to the reporter.
function step(name: string, run: () => Promise<void>) {
  return test.step(name, async () => {
    try {
      await run();
    } catch (error) {
      throw new Error(`${name}: ${error instanceof SafeFailure ? error.message : 'UI_OR_ASSERTION_FAILED'}`);
    }
  });
}

function fixture() {
  const subscription = required('ENTRA_SUBSCRIPTION_ID');
  const metricsId = required('ENTRA_METRICS_RESOURCE_ID');
  const parts = /^\/subscriptions\/([^/]+)\/resourceGroups\/([^/]+)\/providers\/([^/]+\/[^/]+)\/([\w.()-]+)$/i.exec(
    metricsId
  );
  if (!parts || parts[1] !== subscription) {
    throw new SafeFailure('ENTRA_METRICS_RESOURCE_ID must name a top-level resource in ENTRA_SUBSCRIPTION_ID');
  }
  const [, , resourceGroup, metricNamespace, resourceName] = parts;
  const from = required('ENTRA_FROM_UTC');
  const to = required('ENTRA_TO_UTC');
  if (
    ![from, to].every((date) => /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{3})?Z$/.test(date)) ||
    !(Date.parse(from) < Date.parse(to))
  ) {
    throw new SafeFailure('Set an ordered ENTRA_FROM_UTC / ENTRA_TO_UTC ISO UTC fixture window');
  }
  const metricField = required('ENTRA_METRICS_FIELD');
  const metrics: Omit<AzureMonitorQuery, 'refId'> = {
    queryType: AzureQueryType.AzureMonitor,
    subscription,
    azureMonitor: {
      metricNamespace,
      metricName: required('ENTRA_METRICS_NAME'),
      aggregation: required('ENTRA_METRICS_AGGREGATION'),
      timeGrain: required('ENTRA_METRICS_TIME_GRAIN'),
      resources: [{ subscription, resourceGroup, metricNamespace, resourceName }],
    },
  };
  const logs: Omit<AzureMonitorQuery, 'refId'> = {
    queryType: AzureQueryType.LogAnalytics,
    azureLogAnalytics: {
      mode: LogsEditorMode.Raw,
      resultFormat: ResultFormat.Table,
      dashboardTime: true,
      query: required('ENTRA_LOGS_QUERY'),
      resources: [required('ENTRA_LOGS_WORKSPACE_ID')],
    },
  };
  return {
    range: { from, to },
    subscription,
    metricsId,
    resourceName,
    metricField,
    metrics,
    logs,
    logMarker: required('ENTRA_LOGS_MARKER'),
  };
}

const isFiniteNumber = (value: unknown) => typeof value === 'number' && Number.isFinite(value);

test('app control and Entra user return fixture samples, log marker and picker resource', async ({
  context,
  selectors,
  grafanaVersion,
  readProvisionedDataSource,
}, testInfo) => {
  const f = fixture();
  const { uid } = await readProvisionedDataSource({ fileName: provisionedFile });
  const { uid: controlUid } = await readProvisionedDataSource({ fileName: provisionedFile, name: controlName });
  // Do not use plugin-e2e's default page fixture: it adds preference/feature routes.
  const page = await context.newPage();
  const explore = new ExplorePage({ page, selectors, grafanaVersion, request: context.request, testInfo });
  const open = (ds: string, query: Omit<AzureMonitorQuery, 'refId'>) =>
    explore.goto({
      queryParams: new URLSearchParams({
        orgId: '1',
        schemaVersion: '1',
        panes: JSON.stringify({
          entra: {
            datasource: ds,
            queries: [{ ...query, refId, datasource: { type: pluginId, uid: ds } }],
            range: f.range,
          },
        }),
      }),
    });

  const queryFrames = async (ds: string, query: Omit<AzureMonitorQuery, 'refId'>) => {
    const [body] = await Promise.all([
      waitForGrafana(
        page,
        (path, request) => {
          if (!queryPath.test(path)) {
            return false;
          }
          const body = parseJSON<{ queries?: AzureMonitorQuery[] }>(request.postData());
          return (
            body?.queries?.some(
              (q) => q.refId === refId && q.datasource?.uid === ds && q.queryType === query.queryType
            ) ?? false
          );
        },
        true
      ),
      open(ds, query),
    ]);
    return body.results?.[refId]?.frames ?? [];
  };

  const assertMetrics = async (ds: string) => {
    const frames = await queryFrames(ds, f.metrics);
    const samples = frames.some(({ schema, data }) => {
      const fields = schema?.fields ?? [];
      const time = data?.values?.[fields.findIndex((field) => field.type === 'time')];
      const values =
        data?.values?.[
          fields.findIndex(
            (field) =>
              field.type === 'number' && field.name === f.metricField && field.labels?.resourceName === f.resourceName
          )
        ];
      return !!(
        time &&
        values &&
        time.length === values.length &&
        values.some((value, i) => isFiniteNumber(value) && isFiniteNumber(time[i]))
      );
    });
    expect(samples).toBe(true);
  };

  const waitForPicker = (queryFragment: string) =>
    waitForGrafana(page, (path, request) => {
      if (
        path !== `/api/datasources/uid/${uid}${pickerPath}` &&
        !(
          path.startsWith(`/apis/${pluginId}.datasource.grafana.app/`) &&
          path.endsWith(`/datasources/${uid}${pickerPath}`)
        )
      ) {
        return false;
      }
      return parseJSON<{ query?: string }>(request.postData())?.query?.includes(queryFragment) ?? false;
    });

  try {
    await step('Manual Entra sign-in', async () => {
      await explore.goto();
      await page.getByRole('link', { name: 'Sign in with Entra ID', exact: true }).waitFor({ timeout: 15_000 });
      console.log('In the test browser, sign in to Grafana with Entra ID. Do not save credentials.');
      await page.waitForURL((url) => url.origin === origin && !url.pathname.startsWith('/login'), {
        timeout: 5 * 60_000,
      });
      await page.getByRole('button', { name: 'Profile', exact: true }).waitFor({ timeout: 15_000 });
    });
    await step('App control returns fixture metric samples', () => assertMetrics(controlUid));
    await step('Current user returns fixture metric samples', () => assertMetrics(uid));
    await step('Current user returns the fixture Logs row', async () => {
      const frames = await queryFrames(uid, f.logs);
      const found = frames.some(({ schema, data }) => {
        const index =
          schema?.fields?.findIndex((field) => field.name === 'TestMarker' && field.type === 'string') ?? -1;
        return data?.values?.[index]?.includes(f.logMarker);
      });
      expect(found).toBe(true);
    });
    await step('Current user picker returns the exact fixture resource ID', async () => {
      await open(uid, { queryType: AzureQueryType.AzureMonitor });
      const [subscriptions] = await Promise.all([
        waitForPicker('subscriptionURI'),
        page.getByTestId(resourcePicker.select.button).getByRole('button').click({ timeout: 15_000 }),
      ]);
      const subscription = subscriptions.data?.find((item) => item.subscriptionId === f.subscription);
      if (!subscription?.subscriptionName) {
        throw new SafeFailure('FIXTURE_SUBSCRIPTION_MISSING');
      }
      const picker = page.getByRole('dialog', { name: 'Select a resource' });
      await picker.getByText(subscription.subscriptionName, { exact: true }).waitFor({ timeout: 15_000 });
      const [resources] = await Promise.all([
        waitForPicker(`where id contains "${f.resourceName}"`),
        picker.getByTestId(resourcePicker.search.input).fill(f.resourceName, { timeout: 15_000 }),
      ]);
      const item = resources.data?.find(({ id }) => id === f.metricsId);
      if (!item || item.name !== f.resourceName) {
        throw new SafeFailure('FIXTURE_PICKER_RESOURCE_MISSING');
      }
      await picker.getByText(f.resourceName, { exact: true }).waitFor({ timeout: 15_000 });
    });
  } finally {
    await context.close().catch(() => {
      throw new SafeFailure('BROWSER_CONTEXT_CLOSE_FAILED');
    });
  }
});
