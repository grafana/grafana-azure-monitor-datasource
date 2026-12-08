import { type DataQueryRequest, dateTime, type ScopedVars } from '@grafana/data';
import { DataSourceWithBackend } from '@grafana/runtime';
import { firstValueFrom, of } from 'rxjs';

import { createMockInstanceSetttings } from '../mocks/instanceSettings';
import createMockQuery from '../mocks/query';
import { AzureHealthModelsResultFormat, AzureQueryType } from '../dataquery';
import { type AzureMonitorQuery } from '../types/query';

import AzureHealthModelsDatasource from './azure_health_models_datasource';

let replace = (value?: string, _scopedVars?: ScopedVars) => value || '';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: () => ({
    replace: (value?: string, scopedVars?: ScopedVars) => replace(value, scopedVars),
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

  it.each([undefined, AzureHealthModelsResultFormat.ModelGraph, AzureHealthModelsResultFormat.TimeSeries])(
    'sends %s through the standard backend query path without resource reads',
    async (resultFormat) => {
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
              azureHealthModels: { healthModelResourceId: modelID, resultFormat },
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

  it.each([undefined, AzureHealthModelsResultFormat.ModelGraph, AzureHealthModelsResultFormat.TimeSeries])(
    'resolves scoped model and subscription variables while preserving format %s and removing legacy URLs',
    (resultFormat) => {
      const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
      const templateReplace = jest.fn((value?: string) =>
        value === '$sub' ? 'sub-a' : value === '$model' ? modelID : value || ''
      );
      replace = templateReplace;
      const scopedVars: ScopedVars = {
        sub: { text: 'Subscription A', value: 'sub-a' },
        model: { text: 'Model A', value: modelID },
      };
      const query = {
        ...createMockQuery({ subscription: '$sub' }),
        azureHealthModels: {
          healthModelResourceId: '$model',
          resultFormat,
          dataplaneUrl: 'https://old-model.data.cloudhealth.azure.com',
        },
      };
      const interpolated = datasource.applyTemplateVariables(query, scopedVars);
      expect(interpolated).toMatchObject({
        subscription: 'sub-a',
        azureHealthModels: {
          healthModelResourceId: modelID,
          resultFormat,
        },
      });
      expect(interpolated.azureHealthModels).not.toHaveProperty('dataplaneUrl');
      expect(templateReplace).toHaveBeenCalledWith('$sub', scopedVars);
      expect(templateReplace).toHaveBeenCalledWith('$model', scopedVars);
    }
  );

  it('executes a saved query with a model and no legacy query type or format', () => {
    const datasource = new AzureHealthModelsDatasource(createMockInstanceSetttings());
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      azureHealthModels: { healthModelResourceId: modelID },
    });
    expect(datasource.filterQuery(query)).toBe(true);
    expect(datasource.filterQuery({ ...query, hide: true })).toBe(false);
    expect(datasource.filterQuery({ ...query, azureHealthModels: {} })).toBe(false);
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
