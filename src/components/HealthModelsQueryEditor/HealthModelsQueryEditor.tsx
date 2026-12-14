import { useEffect, useState } from 'react';

import { type TimeRange } from '@grafana/data';
import { t } from '@grafana/i18n';
import { EditorFieldGroup, EditorRow, EditorRows } from '@grafana/plugin-ui';
import { type ComboboxOption } from '@grafana/ui';

import { AzureHealthModelsQueryType, AzureQueryType } from '../../dataquery';
import type Datasource from '../../datasource';
import { type AzureMonitorQuery } from '../../types/query';
import { type AzureMonitorErrorish, type VariableOptionGroup } from '../../types/types';

import EntityField from './EntityField';
import HealthModelField from './HealthModelField';
import HealthModelsQueryTypeField from './HealthModelsQueryTypeField';
import SubscriptionField from './SubscriptionField';

interface HealthModelsQueryEditorProps {
  query: AzureMonitorQuery;
  datasource: Datasource;
  subscriptionId?: string;
  range?: TimeRange;
  variableOptionGroup?: VariableOptionGroup;
  onChange: (newQuery: AzureMonitorQuery) => void;
  setError: (source: string, error: AzureMonitorErrorish | undefined) => void;
}

const SUBSCRIPTIONS_ERROR_SOURCE = 'health-models-subscriptions';
const HEALTH_MODELS_ERROR_SOURCE = 'health-models-list';
const ENTITIES_ERROR_SOURCE = 'health-models-entities';
const ROOT_ERROR_SOURCE = 'health-models-root';
const DEFAULT_HEALTH_MODELS_QUERY_TYPE = AzureHealthModelsQueryType.HealthModelSnapshot;
const HEALTH_MODELS_QUERY_TYPES = new Set<AzureHealthModelsQueryType>([
  AzureHealthModelsQueryType.HealthModelSnapshot,
  AzureHealthModelsQueryType.HealthModelHistory,
]);

const HealthModelsQueryEditor = ({
  query,
  datasource,
  subscriptionId,
  range,
  variableOptionGroup,
  onChange,
  setError,
}: HealthModelsQueryEditorProps) => {
  const [subscriptions, setSubscriptions] = useState<Array<ComboboxOption<string>>>([]);
  const [healthModels, setHealthModels] = useState<Array<ComboboxOption<string>>>([]);
  const [loadingSubscriptions, setLoadingSubscriptions] = useState(true);
  const selectedSubscription = query.subscription || subscriptionId || subscriptions[0]?.value;
  const [loadingHealthModels, setLoadingHealthModels] = useState(Boolean(selectedSubscription));
  const [healthModelsSource, setHealthModelsSource] = useState({ datasource, subscriptionId: selectedSubscription });

  // Reset before committing the new source so auto-selection cannot use stale models.
  if (healthModelsSource.datasource !== datasource || healthModelsSource.subscriptionId !== selectedSubscription) {
    setHealthModelsSource({ datasource, subscriptionId: selectedSubscription });
    setHealthModels([]);
    setLoadingHealthModels(Boolean(selectedSubscription));
  }

  const selectedHealthModelResourceId = query.azureHealthModels?.healthModelResourceId;
  const selectedHealthModelsQueryType = query.azureHealthModels?.queryType;
  const selectedEntityName = query.azureHealthModels?.entityName;
  const timestamp = range?.to.toISOString();
  const [entities, setEntities] = useState<Array<ComboboxOption<string>>>([]);
  const [rootEntityName, setRootEntityName] = useState<string>();
  const [loadingEntities, setLoadingEntities] = useState(Boolean(selectedHealthModelResourceId));
  const [entitiesSource, setEntitiesSource] = useState({
    datasource,
    modelId: selectedHealthModelResourceId,
    timestamp,
  });
  if (
    entitiesSource.datasource !== datasource ||
    entitiesSource.modelId !== selectedHealthModelResourceId ||
    entitiesSource.timestamp !== timestamp
  ) {
    setEntitiesSource({ datasource, modelId: selectedHealthModelResourceId, timestamp });
    setEntities([]);
    setRootEntityName(undefined);
    setLoadingEntities(Boolean(selectedHealthModelResourceId));
  }
  const entityOptions = variableOptionGroup
    ? [
        ...entities,
        ...variableOptionGroup.options.map((option) => ({
          label: option.label,
          value: option.value,
          group: variableOptionGroup.label,
        })),
      ]
    : entities;
  const subscriptionOptions = variableOptionGroup
    ? [
        ...subscriptions,
        ...variableOptionGroup.options.map((option) => ({
          label: option.label,
          value: option.value,
          group: variableOptionGroup.label,
        })),
      ]
    : subscriptions;

  useEffect(() => {
    let canceled = false;

    datasource
      .getSubscriptions()
      .then((results) => {
        if (!canceled) {
          setSubscriptions(
            results.map((subscription) => ({
              label: subscription.text,
              value: subscription.value,
              description: subscription.value,
            }))
          );
          setError(SUBSCRIPTIONS_ERROR_SOURCE, undefined);
        }
      })
      .catch((error) => {
        if (!canceled) {
          setError(SUBSCRIPTIONS_ERROR_SOURCE, error);
        }
      })
      .finally(() => {
        if (!canceled) {
          setLoadingSubscriptions(false);
        }
      });

    return () => {
      canceled = true;
    };
  }, [datasource, setError]);

  useEffect(() => {
    let canceled = false;

    if (!selectedSubscription) {
      setError(HEALTH_MODELS_ERROR_SOURCE, undefined);
      return;
    }

    datasource
      .getHealthModels(selectedSubscription)
      .then((results) => {
        if (!canceled) {
          setHealthModels(
            results.map((healthModel) => ({
              label: healthModel.text,
              value: healthModel.value,
              description: healthModel.value,
            }))
          );
          setError(HEALTH_MODELS_ERROR_SOURCE, undefined);
        }
      })
      .catch((error) => {
        if (!canceled) {
          setError(HEALTH_MODELS_ERROR_SOURCE, error);
        }
      })
      .finally(() => {
        if (!canceled) {
          setLoadingHealthModels(false);
        }
      });

    return () => {
      canceled = true;
    };
  }, [datasource, selectedSubscription, setError]);

  useEffect(() => {
    let canceled = false;
    if (!selectedHealthModelResourceId) {
      setError(ENTITIES_ERROR_SOURCE, undefined);
      return;
    }
    datasource
      .getHealthModelEntityOptions(selectedHealthModelResourceId, timestamp)
      .then((result) => {
        if (!canceled) {
          setEntities(
            result.entities.map((entity) => ({
              label: entity.text,
              value: entity.value,
              description: entity.value,
            }))
          );
          setRootEntityName(result.rootEntityName);
          setError(ENTITIES_ERROR_SOURCE, undefined);
        }
      })
      .catch((error) => {
        if (!canceled) {
          setError(ENTITIES_ERROR_SOURCE, error);
        }
      })
      .finally(() => {
        if (!canceled) {
          setLoadingEntities(false);
        }
      });
    return () => {
      canceled = true;
    };
  }, [datasource, selectedHealthModelResourceId, setError, timestamp]);

  useEffect(() => {
    const needsSelection = !loadingEntities && entities.length > 0 && !selectedEntityName && !rootEntityName;
    setError(
      ROOT_ERROR_SOURCE,
      needsSelection
        ? new Error(
            t(
              'components.health-models-query-editor.no-unique-root',
              'No unique root parent was found in the Health Model relationships. Select an entity.'
            )
          )
        : undefined
    );
  }, [entities, loadingEntities, rootEntityName, selectedEntityName, setError]);

  useEffect(() => {
    if (!rootEntityName || selectedEntityName || !selectedHealthModelResourceId) {
      return;
    }
    onChange({
      ...query,
      subscription: selectedSubscription,
      queryType: AzureQueryType.AzureHealthModels,
      azureHealthModels: {
        ...query.azureHealthModels,
        entityName: rootEntityName,
        queryType: selectedHealthModelsQueryType ?? DEFAULT_HEALTH_MODELS_QUERY_TYPE,
      },
    });
  }, [
    onChange,
    query,
    rootEntityName,
    selectedEntityName,
    selectedHealthModelResourceId,
    selectedHealthModelsQueryType,
    selectedSubscription,
  ]);

  useEffect(() => {
    const topHealthModelResourceId = healthModels[0]?.value;
    if (!topHealthModelResourceId || !selectedSubscription || selectedHealthModelResourceId) {
      return;
    }

    onChange({
      ...query,
      subscription: selectedSubscription,
      azureHealthModels: {
        ...query.azureHealthModels,
        healthModelResourceId: topHealthModelResourceId,
        entityName: undefined,
        queryType: query.azureHealthModels?.queryType ?? DEFAULT_HEALTH_MODELS_QUERY_TYPE,
      },
    });
  }, [healthModels, onChange, query, selectedHealthModelResourceId, selectedSubscription]);

  useEffect(() => {
    if (!selectedHealthModelResourceId || selectedHealthModelsQueryType) {
      return;
    }

    onChange({
      ...query,
      subscription: selectedSubscription,
      queryType: AzureQueryType.AzureHealthModels,
      azureHealthModels: {
        ...query.azureHealthModels,
        healthModelResourceId: selectedHealthModelResourceId,
        queryType: DEFAULT_HEALTH_MODELS_QUERY_TYPE,
      },
    });
  }, [onChange, query, selectedHealthModelResourceId, selectedHealthModelsQueryType, selectedSubscription]);

  const onSubscriptionChange = (selection: ComboboxOption<string>) => {
    onChange({
      ...query,
      subscription: selection.value,
      azureHealthModels: {
        ...query.azureHealthModels,
        healthModelResourceId: undefined,
        entityName: undefined,
      },
    });
  };

  const onHealthModelChange = (selection: ComboboxOption<string>) => {
    onChange({
      ...query,
      subscription: selectedSubscription,
      queryType: AzureQueryType.AzureHealthModels,
      azureHealthModels: {
        ...query.azureHealthModels,
        healthModelResourceId: selection.value,
        entityName: undefined,
        queryType: query.azureHealthModels?.queryType ?? DEFAULT_HEALTH_MODELS_QUERY_TYPE,
      },
    });
  };

  const onQueryTypeChange = (selection: ComboboxOption<AzureHealthModelsQueryType>) => {
    if (!selection.value || !HEALTH_MODELS_QUERY_TYPES.has(selection.value)) {
      return;
    }

    onChange({
      ...query,
      subscription: selectedSubscription,
      queryType: AzureQueryType.AzureHealthModels,
      azureHealthModels: {
        ...query.azureHealthModels,
        healthModelResourceId: selectedHealthModelResourceId,
        queryType: selection.value,
      },
    });
  };

  const onEntityChange = (selection: ComboboxOption<string>) => {
    onChange({
      ...query,
      subscription: selectedSubscription,
      queryType: AzureQueryType.AzureHealthModels,
      azureHealthModels: {
        ...query.azureHealthModels,
        entityName: selection.value,
      },
    });
  };

  return (
    <EditorRows>
      <EditorRow>
        <EditorFieldGroup>
          <SubscriptionField
            subscriptions={subscriptionOptions}
            selectedSubscription={selectedSubscription}
            loadingSubscriptions={loadingSubscriptions}
            onSubscriptionChange={onSubscriptionChange}
          />
          <HealthModelField
            healthModels={healthModels}
            selectedHealthModelResourceId={selectedHealthModelResourceId}
            loadingHealthModels={loadingHealthModels}
            hasSelectedSubscription={Boolean(selectedSubscription)}
            onHealthModelChange={onHealthModelChange}
          />
          <HealthModelsQueryTypeField
            selectedHealthModelsQueryType={selectedHealthModelsQueryType}
            disabled={!selectedHealthModelResourceId}
            onQueryTypeChange={onQueryTypeChange}
          />
          {selectedHealthModelResourceId && (
            <EntityField
              entities={entityOptions}
              selectedEntityName={selectedEntityName}
              loading={loadingEntities}
              onChange={onEntityChange}
            />
          )}
        </EditorFieldGroup>
      </EditorRow>
    </EditorRows>
  );
};

export default HealthModelsQueryEditor;
