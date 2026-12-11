import {
  dateTimeFormat,
  type DataFrame,
  type DataQueryRequest,
  type DataQueryResponse,
  type ScopedVars,
} from '@grafana/data';
import { DataSourceWithBackend, getTemplateSrv, type TemplateSrv } from '@grafana/runtime';
import { type Observable } from 'rxjs';
import { map } from 'rxjs/operators';

import { AzureHealthModelsQueryType } from '../dataquery';
import { type AzureMonitorQuery } from '../types/query';
import {
  type AzureAPIResponse,
  type AzureMonitorDataSourceInstanceSettings,
  type AzureMonitorDataSourceJsonData,
} from '../types/types';
import { fetchAllArmPages, routeNames } from '../utils/common';

interface HealthModelResource {
  id: string;
  name: string;
}

const HEALTH_MODELS_API_VERSION = '2026-12-01-preview';

export default class AzureHealthModelsDatasource extends DataSourceWithBackend<
  AzureMonitorQuery,
  AzureMonitorDataSourceJsonData
> {
  resourcePath: string;
  defaultSubscriptionId?: string;

  constructor(
    instanceSettings: AzureMonitorDataSourceInstanceSettings,
    private readonly templateSrv: TemplateSrv = getTemplateSrv()
  ) {
    super(instanceSettings);
    this.resourcePath = routeNames.azureMonitor;
    this.defaultSubscriptionId = instanceSettings.jsonData.subscriptionId;
  }

  filterQuery(query: AzureMonitorQuery): boolean {
    return !query.hide && Boolean(query.azureHealthModels?.healthModelResourceId);
  }

  query(request: DataQueryRequest<AzureMonitorQuery>): Observable<DataQueryResponse> {
    return super.query(request).pipe(
      map((response) => ({
        ...response,
        data: response.data.map((frame: DataFrame) => {
          if (frame.name !== 'nodes') {
            return frame;
          }
          const timestamp = frame.fields.find((field) => field.name === 'detail__snapshotTime')?.values[0];
          if (typeof timestamp !== 'string') {
            return frame;
          }
          return {
            ...frame,
            fields: frame.fields.map((field) =>
              field.name === 'mainstat'
                ? {
                    ...field,
                    config: {
                      ...field.config,
                      displayName: `Snapshot at ${dateTimeFormat(timestamp, {
                        timeZone: 'browser',
                        format: 'h:mm:ss A',
                      })}`,
                    },
                  }
                : field
            ),
          };
        }),
      }))
    );
  }

  applyTemplateVariables(query: AzureMonitorQuery, scopedVars: ScopedVars): AzureMonitorQuery {
    return {
      ...query,
      subscription: query.subscription ? this.templateSrv.replace(query.subscription, scopedVars) : query.subscription,
      azureHealthModels: {
        healthModelResourceId: this.templateSrv.replace(
          query.azureHealthModels?.healthModelResourceId || '',
          scopedVars
        ),
        queryType: query.azureHealthModels?.queryType ?? AzureHealthModelsQueryType.HealthModelSnapshot,
      },
    };
  }

  async getHealthModels(subscriptionId: string): Promise<Array<{ text: string; value: string }>> {
    const resolvedSubscriptionId = this.templateSrv.replace(subscriptionId || this.defaultSubscriptionId || '');
    if (!resolvedSubscriptionId) {
      return [];
    }

    const value = await fetchAllArmPages<HealthModelResource>(
      this.resourcePath,
      `${this.resourcePath}/subscriptions/${resolvedSubscriptionId}/providers/Microsoft.CloudHealth/healthmodels?api-version=${HEALTH_MODELS_API_VERSION}`,
      (path) => this.getResource<AzureAPIResponse<HealthModelResource>>(path)
    );

    return value
      .filter((model) => Boolean(model.id))
      .map((model) => ({
        text: model.name || model.id,
        value: model.id,
      }));
  }
}
