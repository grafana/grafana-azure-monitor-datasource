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

interface HealthModelEntityResource extends HealthModelResource {
  properties?: {
    displayName?: string;
  };
}

interface HealthModelRelationshipResource {
  properties?: {
    parentEntityName?: string;
    childEntityName?: string;
  };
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
        entityName: query.azureHealthModels?.entityName
          ? this.templateSrv.replace(query.azureHealthModels.entityName, scopedVars)
          : undefined,
        healthModelResourceId: this.templateSrv.replace(
          query.azureHealthModels?.healthModelResourceId || '',
          scopedVars
        ),
        queryType: query.azureHealthModels?.queryType ?? AzureHealthModelsQueryType.HealthModelSnapshot,
      },
    };
  }

  async getHealthModelEntityOptions(
    healthModelResourceId: string,
    timestamp?: string
  ): Promise<{ entities: Array<{ text: string; value: string }>; rootEntityName?: string }> {
    const modelId = this.templateSrv.replace(healthModelResourceId);
    const params = new URLSearchParams({ 'api-version': HEALTH_MODELS_API_VERSION });
    if (timestamp) {
      params.set('timestamp', timestamp);
    }
    const [entities, relationships] = await Promise.all([
      fetchAllArmPages<HealthModelEntityResource>(
        this.resourcePath,
        `${this.resourcePath}${modelId}/entities?${params}`,
        (path) => this.getResource<AzureAPIResponse<HealthModelEntityResource>>(path)
      ),
      fetchAllArmPages<HealthModelRelationshipResource>(
        this.resourcePath,
        `${this.resourcePath}${modelId}/relationships?${params}`,
        (path) => this.getResource<AzureAPIResponse<HealthModelRelationshipResource>>(path)
      ),
    ]);
    const names = new Set(entities.map((entity) => entity.name));
    if (entities.some((entity) => typeof entity.name !== 'string' || !entity.name) || names.size !== entities.length) {
      throw new Error('The Health Model entity list contains missing or duplicate entity names.');
    }
    const parents = new Set<string>();
    const children = new Set<string>();
    for (const relationship of relationships) {
      const parent = relationship.properties?.parentEntityName;
      const child = relationship.properties?.childEntityName;
      if (!parent || !child || !names.has(parent) || !names.has(child)) {
        throw new Error('The Health Model relationships contain a missing or invalid entity reference.');
      }
      parents.add(parent);
      children.add(child);
    }
    const roots = entities.filter((entity) => parents.has(entity.name) && !children.has(entity.name));
    const rootEntityName =
      roots.length === 1
        ? roots[0].name
        : relationships.length === 0 && entities.length === 1
          ? entities[0].name
          : undefined;
    return {
      entities: entities.map((entity) => ({
        text: entity.properties?.displayName || entity.name,
        value: entity.name,
      })),
      rootEntityName,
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
