import {
  createTheme,
  type DataFrame,
  type DataQueryRequest,
  dateTime,
  FieldType,
  getDisplayProcessor,
  MappingType,
  toDataFrame,
  type ValueMap,
} from '@grafana/data';
import { DataSourceWithBackend } from '@grafana/runtime';
import { firstValueFrom, of } from 'rxjs';

import { createMockInstanceSetttings } from '../mocks/instanceSettings';
import createMockQuery from '../mocks/query';
import { AzureHealthModelsQueryType, AzureQueryType } from '../dataquery';
import { type AzureMonitorQuery } from '../types/query';

import AzureHealthModelsDatasource from './azure_health_models_datasource';

let replace = (value?: string) => value || '';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: () => ({
    replace: (value?: string) => replace(value),
    getVariables: jest.fn(),
    updateTimeRange: jest.fn(),
    containsTemplate: jest.fn(),
  }),
}));

describe('AzureHealthModelsDatasource', () => {
  const modelID = '/subscriptions/sub-a/resourceGroups/rg/providers/Microsoft.CloudHealth/healthmodels/model-a';

  function queryRequest(queryType: AzureHealthModelsQueryType): DataQueryRequest<AzureMonitorQuery> {
    const from = dateTime('2026-11-24T22:00:00Z');
    const to = dateTime('2026-11-24T23:00:00Z');
    return {
      requestId: 'health-models',
      interval: '1m',
      intervalMs: 60000,
      range: { from, to, raw: { from, to } },
      scopedVars: {},
      targets: [
        createMockQuery({
          queryType: AzureQueryType.AzureHealthModels,
          subscription: 'sub-a',
          azureHealthModels: { healthModelResourceId: modelID, queryType },
        }),
      ],
      timezone: 'utc',
      app: 'explore',
      startTime: 0,
    };
  }

  beforeEach(() => {
    replace = (value?: string) => value || '';
  });

  it.each([AzureHealthModelsQueryType.EntitySnapshot, AzureHealthModelsQueryType.EntityHistory])(
    'sends %s through the standard backend query path without resource reads',
    async (queryType) => {
      const backendQuery = jest.spyOn(DataSourceWithBackend.prototype, 'query').mockReturnValue(of({ data: [] }));
      try {
        const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
        const getResource = jest.spyOn(datasource, 'getResource');
        const request = queryRequest(queryType);
        await firstValueFrom(datasource.query(request));
        expect(backendQuery).toHaveBeenCalledWith(request);
        expect(getResource).not.toHaveBeenCalled();
      } finally {
        backendQuery.mockRestore();
      }
    }
  );

  it('defaults model-only queries to snapshots without mutating the query', () => {
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: '$sub',
      azureHealthModels: { healthModelResourceId: '$model' },
    });
    replace = (value) => (value === '$sub' ? 'sub-a' : value === '$model' ? modelID : value || '');

    expect(datasource.filterQuery(query)).toBe(true);
    expect(datasource.applyTemplateVariables(query, {})).toMatchObject({
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        queryType: AzureHealthModelsQueryType.EntitySnapshot,
      },
    });
    expect(query.azureHealthModels?.queryType).toBeUndefined();
    expect(datasource.filterQuery({ ...query, hide: true })).toBe(false);
    expect(datasource.filterQuery({ ...query, azureHealthModels: {} })).toBe(false);
  });

  it.each([
    { hour: 0, expected: '12:15:42 AM' },
    { hour: 12, expected: '12:15:42 PM' },
    { hour: 18, expected: '6:15:42 PM' },
  ])('formats snapshot time as $expected in browser time without changing health data', async ({ hour, expected }) => {
    const timestamp = new Date(2026, 10, 24, hour, 15, 42, 123).toISOString();
    const nodes = toDataFrame({
      name: 'nodes',
      fields: [
        { name: 'mainstat', type: FieldType.string, values: ['Healthy'], config: { displayName: 'Health state' } },
        { name: 'arc__healthy', type: FieldType.number, values: [1] },
        { name: 'detail__snapshotTime', type: FieldType.string, values: [timestamp] },
      ],
    });
    const history = toDataFrame({
      name: 'entity-one',
      fields: [
        { name: 'time', type: FieldType.time, values: [dateTime(timestamp).valueOf()] },
        { name: 'healthState', type: FieldType.number, values: [0], config: { displayNameFromDS: 'Entity one' } },
      ],
    });
    const backendQuery = jest
      .spyOn(DataSourceWithBackend.prototype, 'query')
      .mockReturnValue(of({ data: [nodes, history] }));
    try {
      const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
      const response = await firstValueFrom(datasource.query(queryRequest(AzureHealthModelsQueryType.EntitySnapshot)));
      const snapshot: DataFrame = response.data[0];
      expect(snapshot.fields[0].config.displayName).toBe(`Snapshot at ${expected}`);
      expect(snapshot.fields.map((field) => field.values)).toEqual([['Healthy'], [1], [timestamp]]);
      expect(nodes.fields[0].config.displayName).toBe('Health state');
      expect(response.data[1]).toEqual(history);
      expect(history.fields[1].config.displayNameFromDS).toBe('Entity one');
    } finally {
      backendQuery.mockRestore();
    }
  });

  it('keeps the query range out of individual health-state legend captions', async () => {
    const mapping: ValueMap = {
      type: MappingType.ValueToText,
      options: {
        '0': { text: 'Healthy', color: '#73BF69', index: 1 },
        '1': { text: 'Degraded', color: '#FADE2A', index: 2 },
        '2': { text: 'Unhealthy', color: '#F2495C', index: 0 },
        '3': { text: 'Unknown', color: '#8E8E8E', index: 3 },
      },
    };
    const request = queryRequest(AzureHealthModelsQueryType.EntityHistory);
    const { from, to } = request.range;
    const times = [from.valueOf(), from.valueOf() + 1000, to.valueOf() - 1000, to.valueOf()];
    const history = toDataFrame({
      name: 'entity-one',
      fields: [
        { name: 'time', type: FieldType.time, values: times },
        {
          name: 'healthState',
          type: FieldType.number,
          values: [0, 1, 2, 3],
          labels: { entityName: 'entity-one' },
          config: { displayNameFromDS: 'Entity one', mappings: [mapping] },
        },
      ],
    });
    const backendQuery = jest.spyOn(DataSourceWithBackend.prototype, 'query').mockReturnValue(of({ data: [history] }));
    try {
      const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
      const first = await firstValueFrom(datasource.query(request));
      const firstFrame: DataFrame = first.data[0];
      const field = firstFrame.fields[1];
      const display = getDisplayProcessor({ field, theme: createTheme() });
      for (const [value, result] of Object.entries(mapping.options)) {
        expect(display(Number(value))).toMatchObject({ text: result.text, color: result.color });
      }
      expect(firstFrame.name).toBe('entity-one');
      expect(firstFrame.fields.map((field) => field.name)).toEqual(['time', 'healthState']);
      expect(firstFrame.fields.map((field) => field.values)).toEqual([times, [0, 1, 2, 3]]);
      expect(field.labels).toEqual({ entityName: 'entity-one' });
      expect(field.config.displayNameFromDS).toBe('Entity one');
      expect(field.config.mappings).toEqual([mapping]);
      expect(history.fields[1].config.mappings).toEqual([mapping]);
    } finally {
      backendQuery.mockRestore();
    }
  });

  it('resolves model and subscription variables without forwarding a legacy saved URL', () => {
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    replace = (value) => (value === '$sub' ? 'sub-a' : value === '$model' ? modelID : value || '');
    const query = {
      ...createMockQuery({ subscription: '$sub' }),
      azureHealthModels: {
        healthModelResourceId: '$model',
        queryType: AzureHealthModelsQueryType.EntitySnapshot,
        dataplaneUrl: 'https://old-model.data.cloudhealth.azure.com',
      },
    };
    expect(datasource.applyTemplateVariables(query, {})).toMatchObject({
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        queryType: AzureHealthModelsQueryType.EntitySnapshot,
      },
    });
    expect(datasource.applyTemplateVariables(query, {}).azureHealthModels).not.toHaveProperty('dataplaneUrl');
  });

  it.each([undefined, ''])(
    'does not replace a query subscription of %p with the datasource default',
    (subscription) => {
      const datasource = new AzureHealthModelsDatasource(
        createMockInstanceSetttings({ jsonData: { subscriptionId: 'default-subscription' } })
      );
      const query = createMockQuery({
        subscription,
        azureHealthModels: {
          healthModelResourceId: modelID,
          queryType: AzureHealthModelsQueryType.EntitySnapshot,
        },
      });

      expect(datasource.applyTemplateVariables(query, {})).toMatchObject({
        subscription,
        azureHealthModels: { healthModelResourceId: modelID },
      });
    }
  );

  it('lists paginated entity options in graph order without fetching relationships', async () => {
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    const path = `azuremonitor${modelID}/entities`;
    const timestamp = '2026-11-24T23:00:00Z';
    replace = (value) => (value === '$model' ? modelID : value || '');
    datasource.getResource = jest
      .fn()
      .mockResolvedValueOnce({
        value: [
          { id: `${modelID}/entities/zulu-entity`, name: 'zulu-entity', properties: { displayName: 'Zulu' } },
          { id: `${modelID}/entities/alpha-entity`, name: 'alpha-entity', properties: { displayName: 'Alpha' } },
        ],
        nextLink: `https://management.azure.com${modelID}/entities?skiptoken=next`,
      })
      .mockResolvedValueOnce({
        value: [{ id: `${modelID}/entities/isolated-entity`, name: 'isolated-entity', properties: {} }],
      });

    expect(await datasource.getHealthModelEntityOptions('$model', timestamp)).toEqual([
      { text: 'Zulu', value: 'zulu-entity' },
      { text: 'Alpha', value: 'alpha-entity' },
      { text: 'isolated-entity', value: 'isolated-entity' },
    ]);
    expect(datasource.getResource).toHaveBeenCalledTimes(2);
    expect(datasource.getResource).toHaveBeenNthCalledWith(1, expect.stringContaining(`${path}?`));
    expect(datasource.getResource).toHaveBeenNthCalledWith(
      1,
      expect.stringContaining(`timestamp=${encodeURIComponent(timestamp)}`)
    );
    expect(datasource.getResource).toHaveBeenNthCalledWith(2, `${path}?skiptoken=next`);
  });

  it('returns an empty list when the subscription cannot be resolved', async () => {
    replace = () => '';
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    datasource.getResource = jest.fn();
    expect(await datasource.getHealthModels('$subscription')).toEqual([]);
    expect(datasource.getResource).not.toHaveBeenCalled();
  });

  it('queries CloudHealth healthmodels and maps paginated results', async () => {
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    const path = 'azuremonitor/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels';
    datasource.getResource = jest
      .fn()
      .mockResolvedValueOnce({
        value: [{ id: `${modelID}-1`, name: 'Health Model 1' }],
        nextLink: `https://management.azure.com${path.slice('azuremonitor'.length)}?skiptoken=next`,
      })
      .mockResolvedValueOnce({ value: [{ id: `${modelID}-2`, name: 'Health Model 2' }] });
    expect(await datasource.getHealthModels('sub-a')).toEqual([
      { text: 'Health Model 1', value: `${modelID}-1` },
      { text: 'Health Model 2', value: `${modelID}-2` },
    ]);
    expect(datasource.getResource).toHaveBeenNthCalledWith(1, `${path}?api-version=2026-12-01-preview`);
    expect(datasource.getResource).toHaveBeenNthCalledWith(2, `${path}?skiptoken=next`);
  });

  it('uses the template-resolved subscription value in the ARM request path', async () => {
    replace = (value) => (value === '$sub' ? 'resolved-subscription' : value || '');
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    datasource.getResource = jest.fn().mockResolvedValue({ value: [] });
    await datasource.getHealthModels('$sub');
    expect(datasource.getResource).toHaveBeenCalledWith(
      'azuremonitor/subscriptions/resolved-subscription/providers/Microsoft.CloudHealth/healthmodels?api-version=2026-12-01-preview'
    );
  });

  it('still uses the datasource default subscription when browsing for models', async () => {
    const datasource = new AzureHealthModelsDatasource(
      createMockInstanceSetttings({ jsonData: { subscriptionId: 'default-subscription' } })
    );
    datasource.getResource = jest.fn().mockResolvedValue({ value: [] });

    await datasource.getHealthModels('');

    expect(datasource.getResource).toHaveBeenCalledWith(
      'azuremonitor/subscriptions/default-subscription/providers/Microsoft.CloudHealth/healthmodels?api-version=2026-12-01-preview'
    );
  });
});
