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
  properties?: {
    dataPlaneUri?: string;
  };
}

interface HealthModelEntityResource extends Omit<HealthModelResource, 'properties'> {
  properties?: {
    displayName?: string;
  };
}

const HEALTH_MODELS_API_VERSION = '2026-12-01';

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
    const modelID = query.azureHealthModels?.healthModelResourceId || '';
    const resolvedModelID = this.templateSrv.replace(modelID, scopedVars);
    return {
      ...query,
      subscription: query.subscription ? this.templateSrv.replace(query.subscription, scopedVars) : query.subscription,
      azureHealthModels: {
        dataplaneUrl: resolvedModelID === modelID ? query.azureHealthModels?.dataplaneUrl : undefined,
        entityName: query.azureHealthModels?.entityName
          ? this.templateSrv.replace(query.azureHealthModels.entityName, scopedVars)
          : undefined,
        healthModelResourceId: resolvedModelID,
        queryType: query.azureHealthModels?.queryType ?? AzureHealthModelsQueryType.EntityHealthSnapshot,
      },
    };
  }

  async getHealthModelEntityOptions(
    healthModelResourceId: string,
    timestamp?: string
  ): Promise<Array<{ text: string; value: string }>> {
    const modelId = this.templateSrv.replace(healthModelResourceId);
    const params = new URLSearchParams({ 'api-version': HEALTH_MODELS_API_VERSION });
    if (timestamp) {
      params.set('timestamp', timestamp);
    }
    const entities = await fetchAllArmPages<HealthModelEntityResource>(
      this.resourcePath,
      `${this.resourcePath}${modelId}/entities?${params}`,
      (path) => this.getResource<AzureAPIResponse<HealthModelEntityResource>>(path)
    );
    const names = new Set(entities.map((entity) => entity.name));
    if (entities.some((entity) => typeof entity.name !== 'string' || !entity.name) || names.size !== entities.length) {
      throw new Error('The Health Model entity list contains missing or duplicate entity names.');
    }
    return entities.map((entity) => ({
      text: entity.properties?.displayName || entity.name,
      value: entity.name,
    }));
  }

  async getHealthModels(
    subscriptionId: string
  ): Promise<Array<{ text: string; value: string; dataplaneUrl?: string }>> {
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
        dataplaneUrl: model.properties?.dataPlaneUri,
      }));
  }
}
