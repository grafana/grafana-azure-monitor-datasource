import { type DataQueryRequest, dateTime } from '@grafana/data';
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
        const from = dateTime('2026-11-24T22:00:00Z');
        const to = dateTime('2026-11-24T23:00:00Z');
        const request: DataQueryRequest<AzureMonitorQuery> = {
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
        await firstValueFrom(datasource.query(request));
        expect(backendQuery).toHaveBeenCalledWith(request);
        expect(getResource).not.toHaveBeenCalled();
      } finally {
        backendQuery.mockRestore();
      }
    }
  );

  it('resolves model and subscription variables without forwarding a legacy saved URL', () => {
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    replace = (value) => (value === '$sub' ? 'sub-a' : value === '$model' ? modelID : value || '');
    const query = {
      ...createMockQuery({ subscription: '$sub' }),
      azureHealthModels: {
        healthModelResourceId: '$model',
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
        dataplaneUrl: 'https://old-model.data.cloudhealth.azure.com',
      },
    };
    expect(datasource.applyTemplateVariables(query, {})).toMatchObject({
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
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
          queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
        },
      });

      expect(datasource.applyTemplateVariables(query, {})).toMatchObject({
        subscription,
        azureHealthModels: { healthModelResourceId: modelID },
      });
    }
  );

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
