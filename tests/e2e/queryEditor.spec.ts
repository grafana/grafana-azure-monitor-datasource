import { type ExplorePage, expect, test } from '@grafana/plugin-e2e';
import { type Locator, type Page } from '@playwright/test';

import { AzureQueryType, LogsEditorMode, ResultFormat } from '../../src/dataquery';
import { components } from '../../src/e2e/selectors';
import type { AzureMonitorQuery } from '../../src/types/query';

import {
  PLACEHOLDER_DATA_SOURCE,
  PLACEHOLDER_SUBSCRIPTION,
  QUERY_DATA_URL,
  exploreUrl,
  mockSubscriptions,
} from './helpers';

const { queryEditor } = components;

// The resource picker's Browse/Recent tabs and filters are behind this toggle, which not every Grafana version turns on.
// Playwright only accepts feature toggles at the top of a spec file, so it applies to every test here.
test.use({ featureToggles: { azureResourcePickerUpdates: true } });

const KQL_QUERY = 'AzureActivity | take 10';
const ARG_QUERY = 'Resources | project name, type | limit 5';

const ARG_FRAME_RESPONSE = {
  results: {
    A: {
      status: 200,
      frames: [
        {
          schema: {
            refId: 'A',
            fields: [
              { name: 'name', type: 'string' },
              { name: 'type', type: 'string' },
            ],
          },
          data: {
            values: [
              ['vm-e2e-1', 'storage-e2e-1'],
              ['microsoft.compute/virtualmachines', 'microsoft.storage/storageaccounts'],
            ],
          },
        },
      ],
    },
  },
};

const serviceSelect = (page: Page) => page.getByTestId(queryEditor.header.select).getByRole('combobox');

const RESOURCE_GRAPH_URL = /\/resources\/resourcegraph\/providers\/Microsoft\.ResourceGraph\/resources\b/;
const LOCATIONS_URL = /\/resources\/azuremonitor\/subscriptions\/[^/]+\/locations\b/;

const pickerResource = (provider: string, name: string) => ({
  id: `/subscriptions/${PLACEHOLDER_SUBSCRIPTION.subscriptionId}/resourceGroups/rg-e2e/providers/${provider}/${name}`,
  name,
  type: provider.toLowerCase(),
  subscriptionId: PLACEHOLDER_SUBSCRIPTION.subscriptionId,
  resourceGroup: 'rg-e2e',
  location: 'northeurope',
});

const PICKER_RESOURCES = [
  pickerResource('Microsoft.Compute/virtualMachines', 'vm-e2e-1'),
  pickerResource('Microsoft.Compute/virtualMachines', 'vm-e2e-2'),
  pickerResource('Microsoft.Storage/storageAccounts', 'storage-e2e-1'),
];

/** Answers the resource picker's Resource Graph queries: a search returns the resources whose ID contains its phrase. */
const mockResourceGraph = async (page: Page) => {
  await page.route(RESOURCE_GRAPH_URL, (route) => {
    const { query } = route.request().postDataJSON() as { query: string };
    const searchPhrase = /where id contains "([^"]*)"/.exec(query)?.[1];
    if (searchPhrase !== undefined) {
      return route.fulfill({ json: { data: PICKER_RESOURCES.filter(({ id }) => id.includes(searchPhrase)) } });
    }
    if (query.includes('subscriptionName')) {
      const { subscriptionId, displayName } = PLACEHOLDER_SUBSCRIPTION;
      return route.fulfill({
        json: {
          data: [
            {
              subscriptionName: displayName,
              subscriptionId,
              subscriptionURI: `/subscriptions/${subscriptionId}`,
              count: PICKER_RESOURCES.length,
            },
          ],
        },
      });
    }
    return route.fulfill({ json: { data: [] } });
  });
};

const mockLocations = async (page: Page) => {
  await page.route(LOCATIONS_URL, (route) =>
    route.fulfill({ json: { value: [{ name: 'northeurope', displayName: 'North Europe' }] } })
  );
};

const METRIC_NAMESPACES_URL = /\/providers\/microsoft\.insights\/metricNamespaces\b/i;
const METRIC_DEFINITIONS_URL = /\/providers\/microsoft\.insights\/metricdefinitions\b/i;

const metricDefinition = (value: string, localizedValue: string) => ({
  name: { value, localizedValue },
  unit: 'Count',
  primaryAggregationType: 'Average',
  supportedAggregationTypes: ['Average', 'Maximum'],
  metricAvailabilities: [{ timeGrain: 'PT1M', retention: 'P93D' }],
  dimensions: [],
});

/** Answers the metric namespace and metric definition lookups for the picker's VMs and storage account. */
const mockMetricMetadata = async (page: Page) => {
  const isStorage = (url: string) => /storageaccounts/i.test(url);
  await page.route(METRIC_NAMESPACES_URL, (route) => {
    const name = isStorage(route.request().url())
      ? 'Microsoft.Storage/storageAccounts'
      : 'Microsoft.Compute/virtualMachines';
    return route.fulfill({
      json: { value: [{ properties: { metricNamespaceName: name }, classification: 'Platform' }] },
    });
  });
  await page.route(METRIC_DEFINITIONS_URL, (route) =>
    route.fulfill({
      json: {
        value: [
          isStorage(route.request().url())
            ? metricDefinition('UsedCapacity', 'Used capacity')
            : metricDefinition('Percentage CPU', 'Percentage CPU'),
        ],
      },
    })
  );
};

const VM_METRICS_QUERY: Omit<AzureMonitorQuery, 'refId'> = {
  queryType: AzureQueryType.AzureMonitor,
  subscription: PLACEHOLDER_SUBSCRIPTION.subscriptionId,
  azureMonitor: {
    resources: [
      {
        subscription: PLACEHOLDER_SUBSCRIPTION.subscriptionId,
        resourceGroup: 'rg-e2e',
        resourceName: 'vm-e2e-1',
        metricNamespace: 'Microsoft.Compute/virtualMachines',
        region: 'northeurope',
      },
    ],
    metricNamespace: 'microsoft.compute/virtualmachines',
    metricName: 'Percentage CPU',
    aggregation: 'Average',
    timeGrain: 'auto',
  },
};

const pickMetric = async (page: Page, metric: string) => {
  const input = page.getByTestId(queryEditor.metricsQueryEditor.metricName.input).getByRole('combobox');
  await input.fill(metric);
  await input.press('Enter');
};

/** Runs the query and returns the azureMonitor part of the query that Explore sent. */
const runAndGetMetricsQuery = async (explorePage: ExplorePage) => {
  const response = await explorePage.runQuery();
  return response.request().postDataJSON().queries[0].azureMonitor;
};

const openResourcePicker = async (page: Page, uid: string) => {
  await page.goto(exploreUrl(uid, { queryType: AzureQueryType.LogAnalytics }));
  await page
    .getByTestId(queryEditor.resourcePicker.select.button)
    .getByRole('button', { name: 'Select a resource' })
    .click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText(PLACEHOLDER_SUBSCRIPTION.displayName, { exact: true })).toBeVisible();
  return dialog;
};

type AnnouncementWindow = Window & { announcements?: string[] };

/**
 * Records the live region's text after every DOM change. Screen readers announce changes to a live region that is
 * already in the DOM, so a change recorded here is one a screen reader is told about. The observer stays on this node,
 * so a remounted region would stop recording.
 */
const recordAnnouncements = (status: Locator) =>
  status.evaluate((element) => {
    const win = window as AnnouncementWindow;
    win.announcements = [];
    new MutationObserver(() => win.announcements?.push(element.textContent ?? '')).observe(element, {
      childList: true,
      subtree: true,
      characterData: true,
    });
  });

/** The announcements recorded so far, without the empty text left when the region is reset. */
const announcements = (page: Page) =>
  page.evaluate(() => ((window as AnnouncementWindow).announcements ?? []).filter(Boolean));

test.describe('Query editor', () => {
  let uid: string;

  test.beforeEach(async ({ createDataSource }) => {
    ({ uid } = await createDataSource(PLACEHOLDER_DATA_SOURCE));
  });

  test.afterEach(async ({ grafanaAPIClient }) => {
    await grafanaAPIClient.deleteDataSourceByUID(uid);
  });

  test.describe('rendering', () => {
    test('smoke: lists every service', { tag: '@plugins' }, async ({ page, explorePage, selectors }) => {
      await page.goto(exploreUrl(uid));
      await expect(page.getByTestId(queryEditor.metricsQueryEditor.container.input)).toBeVisible();

      await serviceSelect(page).click();
      await expect(explorePage.getByGrafanaSelector(selectors.components.Select.option)).toHaveText([
        'Metrics',
        'Logs',
        'Traces',
        'Azure Resource Graph',
      ]);
    });

    test('switches the editor when the service changes', async ({ page }) => {
      await page.goto(exploreUrl(uid));
      await expect(page.getByTestId(queryEditor.metricsQueryEditor.container.input)).toBeVisible();

      await serviceSelect(page).click();
      await page.getByRole('option', { name: 'Logs', exact: true }).click();
      await expect(page.getByTestId(queryEditor.logsQueryEditor.container.input)).toBeVisible();
      await expect(page.getByTestId(queryEditor.metricsQueryEditor.container.input)).toBeHidden();
    });

    for (const queryType of [AzureQueryType.AzureMonitor, AzureQueryType.LogAnalytics, AzureQueryType.AzureTraces]) {
      test(`renders the resource picker for ${queryType}`, async ({ page }) => {
        await page.goto(exploreUrl(uid, { queryType }));

        await expect(
          page.getByTestId(queryEditor.resourcePicker.select.button).getByRole('button', { name: 'Select a resource' })
        ).toBeVisible();
      });
    }
  });

  test.describe('Metrics', () => {
    test('shows the metric fields', async ({ page }) => {
      await page.goto(exploreUrl(uid, { queryType: AzureQueryType.AzureMonitor }));
      const editor = page.getByTestId(queryEditor.metricsQueryEditor.container.input);

      for (const label of ['Metric namespace', 'Metric', 'Aggregation', 'Time grain', 'Top', 'Legend format']) {
        await expect(editor.getByLabel(label, { exact: true })).toBeVisible();
      }
      await expect(editor.getByText('Dimensions', { exact: true })).toBeVisible();
    });

    test.describe('custom namespace', () => {
      test.beforeEach(async ({ page }) => {
        await mockResourceGraph(page);
        await mockSubscriptions(page);
        await mockLocations(page);
        // Registered after mockSubscriptions, whose URL pattern also matches these lookups:
        // Playwright tries the most recently registered route first.
        await mockMetricMetadata(page);
        await page.route(QUERY_DATA_URL, (route) =>
          route.fulfill({ json: { results: { A: { status: 200, frames: [] } } } })
        );
      });

      test('picking the resource namespace does not store it as a custom namespace', async ({ page, explorePage }) => {
        await page.goto(exploreUrl(uid, VM_METRICS_QUERY));

        // A customNamespace sends the query to the per-resource endpoint instead of the Batch API,
        // so picking the resource's own namespace must leave it unset.
        await page.getByRole('combobox', { name: 'Metric namespace' }).click();
        await page.getByRole('option', { name: 'Microsoft.Compute/virtualMachines', exact: true }).click();
        await pickMetric(page, 'Percentage CPU');

        const azureMonitor = await runAndGetMetricsQuery(explorePage);
        expect(azureMonitor.metricNamespace).toBe('microsoft.compute/virtualmachines');
        expect(azureMonitor.customNamespace).toBeFalsy();
      });

      test('changing the resource type drops the custom namespace', async ({ page, explorePage }) => {
        const vmQuery = VM_METRICS_QUERY.azureMonitor!;
        await page.goto(
          exploreUrl(uid, { ...VM_METRICS_QUERY, azureMonitor: { ...vmQuery, customNamespace: 'custom/namespace' } })
        );

        // Switch to a resource of another type. Resources of another type stay disabled while one is selected.
        await page.getByTestId(queryEditor.resourcePicker.select.button).getByRole('button').first().click();
        const dialog = page.getByRole('dialog');
        await expect(dialog.getByText(PLACEHOLDER_SUBSCRIPTION.displayName, { exact: true })).toBeVisible();
        await dialog.getByText('vm-e2e-1', { exact: true }).first().click();
        await dialog.getByRole('textbox', { name: 'Resource search' }).fill('storage');
        await dialog.getByText('storage-e2e-1', { exact: true }).first().click();
        await dialog.getByTestId(queryEditor.resourcePicker.apply.button).click();
        await pickMetric(page, 'Used capacity');

        const azureMonitor = await runAndGetMetricsQuery(explorePage);
        expect(azureMonitor.metricNamespace).toBe('microsoft.storage/storageaccounts');
        expect(azureMonitor.customNamespace).toBeFalsy();
      });
    });
  });

  test.describe('Logs', () => {
    test('shows the KQL query from the URL', async ({ page }) => {
      await page.goto(
        exploreUrl(uid, {
          queryType: AzureQueryType.LogAnalytics,
          azureLogAnalytics: {
            query: KQL_QUERY,
            mode: LogsEditorMode.Raw,
            resultFormat: ResultFormat.Table,
            dashboardTime: true,
          },
        })
      );
      const editor = page.getByTestId(queryEditor.logsQueryEditor.container.input);

      await expect(editor.getByRole('textbox', { name: /editor content/i })).toHaveValue(KQL_QUERY);
      await expect(editor.getByRole('radio', { name: 'Dashboard' })).toBeChecked();
      await expect(page.getByTestId(queryEditor.logsQueryEditor.formatSelection.input)).toContainText('Table');
      await expect(page.getByRole('button', { name: 'Azure logs kick start your query button' })).toBeVisible();
    });
  });

  test.describe('Traces', () => {
    test('shows the event types, operation ID, filters and format', async ({ page }) => {
      await page.goto(exploreUrl(uid, { queryType: AzureQueryType.AzureTraces }));
      const editor = page.getByTestId(queryEditor.tracesQueryEditor.container.input);

      for (const eventType of ['Dependencies', 'Exceptions', 'Requests', 'Traces']) {
        await expect(editor.getByText(eventType, { exact: true })).toBeVisible();
      }
      await expect(editor.getByText('Operation ID', { exact: true })).toBeVisible();
      await expect(editor.getByText('Filters', { exact: true })).toBeVisible();
      await expect(page.getByTestId(queryEditor.logsQueryEditor.formatSelection.input)).toContainText('Table');
    });
  });

  test.describe('Azure Resource Graph', () => {
    const argQuery = (subscriptions?: string[]): Omit<AzureMonitorQuery, 'refId'> => ({
      queryType: AzureQueryType.AzureResourceGraph,
      subscriptions,
      azureResourceGraph: { query: ARG_QUERY, resultFormat: ResultFormat.Table },
    });

    test.beforeEach(async ({ page }) => {
      await mockSubscriptions(page);
    });

    test('selects the first subscription that Azure returns', async ({ page }) => {
      await page.goto(exploreUrl(uid, argQuery()));

      await expect(page.getByTestId(queryEditor.argsQueryEditor.subscriptions.input)).toContainText(
        PLACEHOLDER_SUBSCRIPTION.displayName
      );
      await expect(page.getByRole('textbox', { name: /editor content/i })).toHaveValue(ARG_QUERY);
    });

    test('sends the query and renders the returned frame', async ({ page }) => {
      await page.route(QUERY_DATA_URL, (route) => route.fulfill({ json: ARG_FRAME_RESPONSE }));
      const requestPromise = page.waitForRequest((request) => QUERY_DATA_URL.test(request.url()));

      await page.goto(exploreUrl(uid, argQuery([PLACEHOLDER_SUBSCRIPTION.subscriptionId])));
      const request = await requestPromise;

      expect(request.postData()).toContain(ARG_QUERY);
      expect(request.postData()).toContain(PLACEHOLDER_SUBSCRIPTION.subscriptionId);
      await expect(page.getByText('vm-e2e-1')).toBeVisible();
    });

    test('shows the error that the backend returns', async ({ page }) => {
      await page.route(QUERY_DATA_URL, (route) =>
        route.fulfill({
          status: 400,
          json: { results: { A: { status: 500, error: 'mocked resource graph failure', frames: [] } } },
        })
      );

      await page.goto(exploreUrl(uid, argQuery([PLACEHOLDER_SUBSCRIPTION.subscriptionId])));

      await expect(page.getByText('mocked resource graph failure')).toBeVisible();
    });
  });

  test.describe('Resource picker announcements', () => {
    test.beforeEach(async ({ page }) => {
      await mockResourceGraph(page);
      await mockSubscriptions(page);
      await mockLocations(page);
    });

    test('announces search results through a visually hidden live region', async ({ page }) => {
      const dialog = await openResourcePicker(page, uid);
      const status = dialog.getByRole('status');
      await expect(status).toHaveAttribute('aria-live', 'polite');
      await expect(status).toBeEmpty();
      const box = await status.boundingBox();
      expect(box?.width).toBeLessThanOrEqual(1);
      expect(box?.height).toBeLessThanOrEqual(1);
      await recordAnnouncements(status);

      const search = dialog.getByRole('textbox', { name: 'Resource search' });

      await search.fill('vm-e2e');
      await expect(status).toMatchAriaSnapshot('- status: 2 resources found');
      await expect(dialog.getByText('vm-e2e-2', { exact: true })).toBeVisible();

      // Same number of results: the region must change again for the screen reader to repeat it
      await search.fill('vm-e2e-');
      await expect.poll(() => announcements(page)).toEqual(['2 resources found', '2 resources found']);

      await search.fill('storage');
      await expect(status).toHaveText('1 resource found');

      await search.fill('matches-nothing');
      await expect(status).toHaveText('No resources found');
      await expect(dialog.getByRole('cell', { name: 'No resources found' })).toBeVisible();

      await expect
        .poll(() => announcements(page))
        .toEqual(['2 resources found', '2 resources found', '1 resource found', 'No resources found']);

      await search.clear();
      await expect(status).toBeEmpty();
    });

    test('announces filter results and keeps the live region mounted across tabs', async ({ page }) => {
      const dialog = await openResourcePicker(page, uid);
      const status = dialog.getByRole('status');
      const statusNode = await status.elementHandle();
      await recordAnnouncements(status);

      await dialog.getByRole('textbox', { name: 'Resource search' }).fill('vm-e2e');
      await expect(status).toHaveText('2 resources found');

      await dialog.getByRole('tab', { name: 'Recent' }).click();
      await expect(dialog.getByText('No recent resources found')).toBeVisible();
      await expect(status).toBeEmpty();
      expect(await statusNode?.evaluate((node) => node.isConnected)).toBe(true);

      await dialog.getByRole('tab', { name: 'Browse' }).click();
      expect(await statusNode?.evaluate((node) => node.isConnected)).toBe(true);

      await dialog.getByTestId(queryEditor.resourcePicker.filters.location.input).click();
      await page.getByRole('option', { name: 'North Europe' }).click();
      await expect(status).toHaveText('1 subscription found');

      await expect.poll(() => announcements(page)).toEqual(['2 resources found', '1 subscription found']);
    });
  });
});
