import { type DataFrame, type DataQueryRequest, dateTime, FieldType, toDataFrame } from '@grafana/data';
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

  it.each([AzureHealthModelsQueryType.EntityHealthSnapshot, AzureHealthModelsQueryType.EntityHealthHistory])(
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

  it('defaults queries without a type to snapshots without mutating the query', () => {
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: '$sub',
      azureHealthModels: {
        healthModelResourceId: modelID,
        dataPlaneUri: 'https://model-a.data.cloudhealth.azure.com',
      },
    });
    replace = (value) => (value === '$sub' ? 'sub-a' : value || '');

    expect(datasource.filterQuery(query)).toBe(true);
    const interpolated = datasource.applyTemplateVariables(query, {});
    expect(interpolated).toMatchObject({
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        dataPlaneUri: 'https://model-a.data.cloudhealth.azure.com',
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
      },
    });
    expect(query.subscription).toBe('$sub');
    expect(query.azureHealthModels?.queryType).toBeUndefined();
    expect(datasource.filterQuery({ ...query, hide: true })).toBe(false);
    expect(datasource.filterQuery({ ...query, azureHealthModels: {} })).toBe(false);
  });

  it.each([
    { timezone: 'utc', expected: '2026-11-24 00:15:42 +00:00' },
    { timezone: 'America/New_York', expected: '2026-11-23 19:15:42 -05:00' },
  ])(
    'includes the snapshot date in the $timezone request timezone without changing health data',
    async ({ timezone, expected }) => {
      const timestamp = '2026-11-24T00:15:42.123Z';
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
        const response = await firstValueFrom(
          datasource.query({ ...queryRequest(AzureHealthModelsQueryType.EntityHealthSnapshot), timezone })
        );
        const snapshot: DataFrame = response.data[0];
        expect(snapshot.fields[0].config.displayName).toBe(`Snapshot at ${expected}`);
        expect(snapshot.fields.map((field) => field.values)).toEqual([['Healthy'], [1], [timestamp]]);
        expect(nodes.fields[0].config.displayName).toBe('Health state');
        expect(response.data[1]).toEqual(history);
        expect(history.fields[1].config.displayNameFromDS).toBe('Entity one');
      } finally {
        backendQuery.mockRestore();
      }
    }
  );

  it('resolves the model variable without reusing another model endpoint', () => {
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    replace = (value) => (value === '$sub' ? 'sub-a' : value === '$model' ? modelID : value || '');
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: '$sub',
      azureHealthModels: {
        healthModelResourceId: '$model',
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
        dataPlaneUri: 'https://old-model.data.cloudhealth.azure.com',
      },
    });
    const interpolated = datasource.applyTemplateVariables(query, {});
    expect(interpolated).toMatchObject({
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
      },
    });
    expect(interpolated.azureHealthModels?.dataPlaneUri).toBeUndefined();
  });

  it.each([undefined, ''])(
    'does not replace a query subscription of %p with the datasource default',
    (subscription) => {
      const datasource = new AzureHealthModelsDatasource(
        createMockInstanceSetttings({ jsonData: { subscriptionId: 'default-subscription' } })
      );
      const query = createMockQuery({
        queryType: AzureQueryType.AzureHealthModels,
        subscription,
        azureHealthModels: {
          healthModelResourceId: modelID,
          queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
        },
      });

      expect(datasource.applyTemplateVariables(query, {})).toMatchObject({
        subscription,
        azureHealthModels: { healthModelResourceId: modelID },
      });
    }
  );

  it('lists paginated entity options at the requested time without fetching relationships', async () => {
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    const timestamp = '2026-11-24T23:00:00Z';
    const params = `api-version=2026-12-01-preview&timestamp=${encodeURIComponent(timestamp)}`;
    const entitiesPath = `azuremonitor${modelID}/entities`;
    replace = (value) => (value === '$model' ? modelID : value || '');
    datasource.getResource = jest.fn().mockImplementation(async (path: string) => {
      if (path === `${entitiesPath}?${params}`) {
        return {
          value: [
            { id: `${modelID}/entities/zulu-entity`, name: 'zulu-entity', properties: { displayName: 'Zulu' } },
            { id: `${modelID}/entities/alpha-entity`, name: 'alpha-entity', properties: { displayName: 'Alpha' } },
          ],
          nextLink: `https://management.azure.com${modelID}/entities?skiptoken=next`,
        };
      }
      if (path === `${entitiesPath}?skiptoken=next`) {
        return {
          value: [{ name: 'isolated-entity', properties: {} }],
        };
      }
      throw new Error(`Unexpected resource request: ${path}`);
    });

    expect(await datasource.getHealthModelEntityOptions('$model', timestamp)).toEqual([
      { text: 'Zulu', value: 'zulu-entity' },
      { text: 'Alpha', value: 'alpha-entity' },
      { text: 'isolated-entity', value: 'isolated-entity' },
    ]);
    expect(datasource.getResource).toHaveBeenCalledTimes(2);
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
        value: [
          {
            id: `${modelID}-1`,
            name: 'Health Model 1',
            properties: { dataPlaneUri: 'https://model-1.data.cloudhealth.azure.com' },
          },
        ],
        nextLink: `https://management.azure.com${path.slice('azuremonitor'.length)}?skiptoken=next`,
      })
      .mockResolvedValueOnce({
        value: [
          {
            id: `${modelID}-2`,
            name: 'Health Model 2',
            properties: { dataPlaneUri: 'https://model-2.data.cloudhealth.azure.com' },
          },
        ],
      });
    expect(await datasource.getHealthModels('sub-a')).toEqual([
      {
        text: 'Health Model 1',
        value: `${modelID}-1`,
        dataPlaneUri: 'https://model-1.data.cloudhealth.azure.com',
      },
      {
        text: 'Health Model 2',
        value: `${modelID}-2`,
        dataPlaneUri: 'https://model-2.data.cloudhealth.azure.com',
      },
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
      expect.stringContaining(
        'azuremonitor/subscriptions/resolved-subscription/providers/Microsoft.CloudHealth/healthmodels?api-version='
      )
    );
  });

  it('still uses the datasource default subscription when browsing for models', async () => {
    const datasource = new AzureHealthModelsDatasource(
      createMockInstanceSetttings({ jsonData: { subscriptionId: 'default-subscription' } })
    );
    datasource.getResource = jest.fn().mockResolvedValue({ value: [] });

    await datasource.getHealthModels('');

    expect(datasource.getResource).toHaveBeenCalledWith(
      expect.stringContaining(
        'azuremonitor/subscriptions/default-subscription/providers/Microsoft.CloudHealth/healthmodels?api-version='
      )
    );
  });
});
