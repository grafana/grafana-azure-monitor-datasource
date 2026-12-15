import { type DataFrameJSON, DataFrameType, FieldType, MappingType } from '@grafana/data';
import { type DataSourceSettings, expect, test as grafanaTest } from '@grafana/plugin-e2e';
import { type Locator } from '@playwright/test';

import { AzureHealthModelsQueryType, AzureQueryType } from '../../src/dataquery';
import { components as pluginSelectors } from '../../src/e2e/selectors';
import { type AzureMonitorQuery } from '../../src/types/query';

import {
  PLACEHOLDER_DATA_SOURCE,
  PLACEHOLDER_SUBSCRIPTION,
  PLUGIN_TYPE,
  QUERY_DATA_URL,
  exploreUrl,
  mockSubscriptions,
} from './helpers';

const FROM = '2026-10-20T12:00:00.000Z';
const TO = '2026-10-20T13:00:00.000Z';
const SNAPSHOT_TIME = '2026-10-20T13:00:00Z';
const MODEL_ID = `/subscriptions/${PLACEHOLDER_SUBSCRIPTION.subscriptionId}/resourceGroups/rg-e2e/providers/Microsoft.CloudHealth/healthmodels/checkout-e2e`;
const MODEL_NAME = 'checkout-e2e';
const HEALTH_STATES = [
  { label: 'Healthy', color: '#73BF69', rgb: 'rgb(115, 191, 105)', index: 1 },
  { label: 'Degraded', color: '#FADE2A', rgb: 'rgb(250, 222, 42)', index: 2 },
  { label: 'Unhealthy', color: '#F2495C', rgb: 'rgb(242, 73, 92)', index: 0 },
  { label: 'Unknown', color: '#8E8E8E', rgb: 'rgb(142, 142, 142)', index: 3 },
];
const ENTITIES = [
  { id: 'checkout-api', title: 'Checkout API' },
  { id: 'payment-queue', title: 'Payment queue' },
  { id: 'inventory-db', title: 'Inventory database' },
  { id: 'nightly-batch', title: 'Nightly batch' },
];
const ARC_STATES = [HEALTH_STATES[2], HEALTH_STATES[0], HEALTH_STATES[1], HEALTH_STATES[3]];
const RANGE_NOTICE = {
  severity: 'info' as const,
  text:
    'Azure Monitor Health Models snapshots show entity health at the end of the selected time range; ' +
    'timelines show entity health changes over the entire selected time range.',
};

// Wire-format fixtures mirror healthmodels/frames.go; they are not frontend data conversions.
const SNAPSHOT_FRAMES: DataFrameJSON[] = [
  {
    schema: {
      name: 'nodes',
      refId: 'A',
      meta: { preferredVisualisationType: 'nodeGraph', notices: [RANGE_NOTICE] },
      fields: [
        { name: 'id', type: FieldType.string },
        { name: 'title', type: FieldType.string },
        { name: 'subtitle', type: FieldType.string },
        { name: 'mainstat', type: FieldType.string, config: { displayName: `Snapshot at ${SNAPSHOT_TIME}` } },
        ...ARC_STATES.map(({ label, color }) => ({
          name: `arc__${label.toLowerCase()}`,
          type: FieldType.number,
          config: { displayName: label, color: { mode: 'fixed', fixedColor: color } },
        })),
        {
          name: 'detail__snapshotTime',
          type: FieldType.string,
          config: { displayName: 'Snapshot time (range end)' },
        },
      ],
    },
    data: {
      values: [
        ENTITIES.map(({ id }) => id),
        ENTITIES.map(({ title }) => title),
        ENTITIES.map(() => ''),
        HEALTH_STATES.map(({ label }) => label),
        ...ARC_STATES.map(({ label }) => HEALTH_STATES.map((state) => Number(state.label === label))),
        ENTITIES.map(() => SNAPSHOT_TIME),
      ],
    },
  },
  {
    schema: {
      name: 'edges',
      refId: 'A',
      meta: { preferredVisualisationType: 'nodeGraph' },
      fields: [
        { name: 'id', type: FieldType.string },
        { name: 'source', type: FieldType.string },
        { name: 'target', type: FieldType.string },
      ],
    },
    data: {
      values: [
        ['checkout-to-payment', 'checkout-to-inventory', 'payment-to-batch'],
        ['checkout-api', 'checkout-api', 'payment-queue'],
        ['payment-queue', 'inventory-db', 'nightly-batch'],
      ],
    },
  },
];

const HISTORY_FRAMES: DataFrameJSON[] = [
  {
    schema: {
      name: 'checkout-api',
      refId: 'A',
      meta: {
        type: DataFrameType.TimeSeriesMulti,
        preferredVisualisationType: 'graph',
        preferredVisualisationPluginId: 'state-timeline',
        notices: [RANGE_NOTICE],
      },
      fields: [
        { name: 'time', type: FieldType.time },
        {
          name: 'healthState',
          type: FieldType.number,
          labels: { entityName: 'checkout-api', displayName: 'Checkout API' },
          config: {
            displayNameFromDS: 'Checkout API',
            color: { mode: 'palette-classic' },
            mappings: [
              {
                type: MappingType.ValueToText,
                options: Object.fromEntries(
                  HEALTH_STATES.map(({ label, color, index }, value) => [value, { text: label, color, index }])
                ),
              },
            ],
            custom: { lineInterpolation: 'stepAfter', hideValues: true },
          },
        },
      ],
    },
    data: {
      values: [
        [FROM, '2026-10-20T12:10:00Z', '2026-10-20T12:25:00Z', '2026-10-20T12:40:00Z', TO].map(Date.parse),
        [0, 1, 2, 3, 0],
      ],
    },
  },
];

interface HealthModelFixture {
  dataSource: DataSourceSettings;
  queries: AzureMonitorQuery[];
}

const test = grafanaTest.extend<{ healthModel: HealthModelFixture }>({
  healthModel: [
    async ({ createDataSource, grafanaAPIClient, page }, use) => {
      const dataSource = await createDataSource(PLACEHOLDER_DATA_SOURCE);
      const queries: AzureMonitorQuery[] = [];

      try {
        await mockSubscriptions(page);
        await page.route(
          (url) =>
            url.pathname.includes('/resources/') &&
            (url.pathname.includes(`/${dataSource.uid}/`) || url.pathname.includes(`/${dataSource.id}/`)),
          (route) => {
            if (new URL(route.request().url()).pathname.endsWith('/entities')) {
              return route.fulfill({
                json: {
                  value: ENTITIES.map(({ id, title }) => ({
                    id: `${MODEL_ID}/entities/${id}`,
                    name: id,
                    properties: { displayName: title },
                  })),
                },
              });
            }
            if (route.request().url().includes('/providers/Microsoft.CloudHealth/healthmodels')) {
              return route.fulfill({ json: { value: [{ id: MODEL_ID, name: MODEL_NAME }] } });
            }
            if (/\/azuremonitor\/subscriptions\/?$/.test(new URL(route.request().url()).pathname)) {
              return route.fallback();
            }
            return route.fulfill({ status: 404, json: { message: 'Unmocked Health Models test resource' } });
          }
        );
        await page.route(QUERY_DATA_URL, (route) => {
          const submitted = (route.request().postDataJSON() as { queries: AzureMonitorQuery[] }).queries;
          queries.push(...submitted);
          const queryType = submitted[0]?.azureHealthModels?.queryType;
          const frames =
            queryType === AzureHealthModelsQueryType.EntityHealthSnapshot
              ? SNAPSHOT_FRAMES
              : queryType === AzureHealthModelsQueryType.EntityHealthHistory
                ? HISTORY_FRAMES
                : undefined;

          return route.fulfill({
            status: frames ? 200 : 400,
            json: {
              results: {
                A: frames
                  ? { status: 200, frames }
                  : { status: 400, error: 'Unexpected query in Health Models E2E fixture', frames: [] },
              },
            },
          });
        });

        await use({ dataSource, queries });
      } finally {
        const deleted = await grafanaAPIClient.deleteDataSourceByUID(dataSource.uid);
        expect(deleted.ok()).toBe(true);
      }
    },
    { auto: true },
  ],
});

test.use({
  openFeature: { flags: { 'grafana-azure-monitor-datasource.health-models': true } },
  timezoneId: 'America/New_York',
  userPreferences: { timezone: 'browser', language: 'en-US' },
});

const renderedColors = (locator: Locator) =>
  locator.evaluateAll((elements) =>
    elements
      .filter((element) => {
        const bounds = element.getBoundingClientRect();
        return bounds.width > 1 && bounds.height > 1;
      })
      .flatMap((element) => {
        const style = getComputedStyle(element);
        return [style.fill, style.stroke, style.backgroundColor, style.borderColor];
      })
  );

test('renders a model snapshot as a native Node graph with end-time health', async ({
  healthModel: { dataSource, queries },
  explorePage,
  page,
  selectors,
}) => {
  // Selecting a model without a subtype should default to a snapshot before sending the query.
  const url = new URL(
    exploreUrl(dataSource.uid, {
      queryType: AzureQueryType.AzureHealthModels,
      subscription: PLACEHOLDER_SUBSCRIPTION.subscriptionId,
      azureHealthModels: { healthModelResourceId: MODEL_ID },
    }),
    'http://grafana.invalid'
  );
  await explorePage.goto({ queryParams: url.searchParams });

  const editor = explorePage.getQueryEditorRow('A');
  await expect(
    explorePage.getByGrafanaSelector(pluginSelectors.queryEditor.header.select, { root: editor })
  ).toContainText('Health Models');
  const queryType = editor.getByRole('combobox', { name: 'Azure Monitor Health Models query type' });
  await expect(queryType).toHaveValue('Entity Snapshot');
  await queryType.click();
  await expect(page.getByRole('listbox').getByRole('option')).toHaveText(['Entity Snapshot', 'Entity History']);
  await page.keyboard.press('Escape');

  await expect(editor.getByRole('combobox', { name: 'Azure Monitor Health Models entity' })).toHaveValue(
    ENTITIES[0].title
  );
  await expect(explorePage.runQuery()).toBeOK();
  await expect.poll(() => queries.at(-1)?.azureHealthModels?.queryType).toBe('Entity Health Snapshot');
  expect(queries.at(-1)).toMatchObject({
    datasource: { type: PLUGIN_TYPE, uid: dataSource.uid },
    subscription: PLACEHOLDER_SUBSCRIPTION.subscriptionId,
    azureHealthModels: {
      healthModelResourceId: MODEL_ID,
      entityName: ENTITIES[0].id,
      queryType: 'Entity Health Snapshot',
    },
  });

  const graph = page.getByRole('region', { name: 'Node graph', exact: true });
  await expect(graph).toBeVisible();
  for (const [index, { title }] of ENTITIES.entries()) {
    const node = graph.getByLabel(`Node: ${title}`, { exact: true });
    await expect(node.getByText(title, { exact: true })).toBeVisible();
    await expect(node.getByText(HEALTH_STATES[index].label, { exact: true })).toBeVisible();
    await expect.poll(() => renderedColors(node.locator('path, circle'))).toContain(HEALTH_STATES[index].rgb);
    await expect(graph.getByRole('button', { name: `Only ${HEALTH_STATES[index].label} selected` })).toHaveText(
      HEALTH_STATES[index].label
    );
  }
  for (const edge of [
    'Edge from: checkout-api to: payment-queue',
    'Edge from: checkout-api to: inventory-db',
    'Edge from: payment-queue to: nightly-batch',
  ]) {
    const line = graph.getByLabel(edge, { exact: true }).locator('path, line').first();
    await expect
      .poll(() => line.evaluate((element) => (element as SVGGeometryElement).getTotalLength()))
      .toBeGreaterThan(0);
    await expect(line).not.toHaveCSS('stroke', 'none');
  }
  await expect(graph.getByText('Snapshot at 9:00:00 AM', { exact: true })).toBeVisible();
  await expect(graph.getByText(/(?:Healthy|Degraded|Unhealthy|Unknown) \(/)).toHaveCount(0);

  await graph.getByLabel('Node: Checkout API', { exact: true }).click();
  const details = page.getByRole('menu', { name: 'Context menu' });
  await expect(details.getByRole('cell', { name: 'Snapshot time (range end):', exact: true })).toBeVisible();
  await expect(details.getByRole('cell', { name: SNAPSHOT_TIME, exact: true })).toBeVisible();
  await expect(explorePage.getByGrafanaSelector(selectors.components.Panels.Panel.PanelDataErrorMessage)).toBeHidden();
  await expect(page.getByText('Unexpected query in Health Models E2E fixture', { exact: true })).toBeHidden();
  await expect(graph.getByText(/Data is missing|No data|Unexpected error|\bJSON\b/)).toBeHidden();
});

test('renders model history as a native State timeline with mapped labels and colors', async ({
  healthModel: { dataSource, queries },
  explorePage,
  page,
  selectors,
}) => {
  const url = new URL(
    exploreUrl(dataSource.uid, {
      queryType: AzureQueryType.AzureHealthModels,
      subscription: PLACEHOLDER_SUBSCRIPTION.subscriptionId,
      azureHealthModels: {
        healthModelResourceId: MODEL_ID,
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
      },
    }),
    'http://grafana.invalid'
  );
  await explorePage.goto({ queryParams: url.searchParams });
  const editor = explorePage.getQueryEditorRow('A');
  await expect(editor).toContainText(dataSource.name);
  await expect(editor.getByRole('combobox', { name: 'Azure Monitor Health Model', exact: true })).toHaveValue(
    MODEL_NAME
  );

  await editor.getByRole('combobox', { name: 'Azure Monitor Health Models query type' }).click();
  await page.getByRole('listbox').getByRole('option', { name: 'Entity History', exact: true }).click();
  await expect(editor.getByRole('combobox', { name: 'Azure Monitor Health Models query type' })).toHaveValue(
    'Entity History'
  );

  await expect(explorePage.runQuery()).toBeOK();
  expect(queries.at(-1)).toMatchObject({
    datasource: { type: PLUGIN_TYPE, uid: dataSource.uid },
    subscription: PLACEHOLDER_SUBSCRIPTION.subscriptionId,
    azureHealthModels: {
      healthModelResourceId: MODEL_ID,
      entityName: ENTITIES[0].id,
      queryType: 'Entity History',
    },
  });

  const timeline = page.getByRole('region', { name: 'State timeline', exact: true });
  await expect(timeline).toBeVisible();
  await expect(timeline.locator('canvas').first()).toBeVisible();
  for (const { label, rgb } of HEALTH_STATES) {
    const legendItem = explorePage.getByGrafanaSelector(selectors.components.VizLegend.seriesName(label), {
      root: timeline,
    });
    await expect(legendItem).toHaveText(label);
    await expect.poll(() => renderedColors(legendItem.locator('*'))).toContain(rgb);
  }
  const plot = timeline.locator('.u-over');
  await plot.hover({
    position: await plot.evaluate((element) => ({ x: element.clientWidth / 2, y: element.clientHeight / 2 })),
  });
  const tooltip = explorePage.getByGrafanaSelector(selectors.components.Panels.Visualization.Tooltip.Wrapper);
  await expect(tooltip).toContainText('Checkout API');
  await expect(tooltip).toContainText('Unhealthy');
  await expect(timeline.getByText(/(?:Healthy|Degraded|Unhealthy|Unknown) \(/)).toHaveCount(0);
  await expect(
    explorePage.getByGrafanaSelector(selectors.components.Panels.Panel.PanelDataErrorMessage, { root: timeline })
  ).toBeHidden();
  await expect(timeline.getByText(/Data is missing|No data|Unexpected error|\bJSON\b/)).toBeHidden();
});
