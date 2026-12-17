import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { firstValueFrom, Subject } from 'rxjs';

import { dateTime } from '@grafana/data';
import { mockComboboxRect } from '@grafana/test-utils';

import { AzureHealthModelsQueryType, AzureQueryType } from '../../dataquery';
import createMockDatasource from '../../mocks/datasource';
import createMockQuery from '../../mocks/query';
import { selectOptionInTest } from '../../utils/testUtils';

import HealthModelsQueryEditor from './HealthModelsQueryEditor';

describe('HealthModelsQueryEditor', () => {
  const modelID = '/subscriptions/sub-a/resourceGroups/rg/providers/Microsoft.CloudHealth/healthmodels/model-a';

  it.each(['model', 'subscription'])('updates the query when selecting another %s', async (selection) => {
    const otherModelID = modelID + '-other';
    const datasource = createMockDatasource({
      getSubscriptions: jest.fn().mockResolvedValue([
        { text: 'Subscription A', value: 'sub-a' },
        { text: 'Subscription B', value: 'sub-b' },
      ]),
      getHealthModels: jest.fn().mockResolvedValue([
        { text: 'Model A', value: modelID, dataPlaneUri: 'https://model-a.data.cloudhealth.azure.com' },
        { text: 'Model B', value: otherModelID, dataPlaneUri: 'https://model-b.data.cloudhealth.azure.com' },
      ]),
    });
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        dataPlaneUri: 'https://model-a.data.cloudhealth.azure.com',
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
      },
    });
    const onChange = jest.fn();
    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={onChange} setError={jest.fn()} />);
    await waitFor(() => expect(datasource.getHealthModels).toHaveBeenCalled());
    const label = selection === 'model' ? 'Azure Monitor Health Model' : 'Azure Monitor Health Models subscription';
    await selectOptionInTest(
      screen.getByRole('combobox', { name: label }),
      selection === 'model' ? 'Model B' : 'Subscription B'
    );
    await waitFor(() => expect(onChange).toHaveBeenCalled());
    const updated = onChange.mock.calls.at(-1)?.[0];
    expect(updated.subscription).toBe(selection === 'model' ? 'sub-a' : 'sub-b');
    if (selection === 'model') {
      expect(updated.azureHealthModels.healthModelResourceId).toBe(otherModelID);
      expect(updated.azureHealthModels.dataPlaneUri).toBe('https://model-b.data.cloudhealth.azure.com');
    } else {
      expect(updated.azureHealthModels.healthModelResourceId).toBeUndefined();
      expect(updated.azureHealthModels.dataPlaneUri).toBeUndefined();
    }
  });

  beforeAll(() => {
    mockComboboxRect();
  });

  it('shows loading health models for an automatically selected subscription', async () => {
    const user = userEvent.setup();
    const healthModelsResponse = new Subject<Array<{ text: string; value: string }>>();
    const getSubscriptions = jest.fn().mockResolvedValue([{ text: 'Subscription A', value: 'sub-a' }]);
    const getHealthModels = jest.fn().mockReturnValue(firstValueFrom(healthModelsResponse));
    const datasource = createMockDatasource({ getSubscriptions, getHealthModels });
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: undefined,
      azureHealthModels: {},
    });

    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={jest.fn()} setError={jest.fn()} />);

    await waitFor(() => expect(getHealthModels).toHaveBeenCalledWith('sub-a'));
    await user.click(screen.getByRole('combobox', { name: 'Azure Monitor Health Model' }));

    expect(await screen.findByText('Loading options...')).toBeInTheDocument();
    expect(screen.queryByText('No health models found')).not.toBeInTheDocument();

    await act(async () => {
      healthModelsResponse.next([
        { text: 'Health Model A', value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-a' },
      ]);
    });

    expect(await screen.findByRole('option', { name: /Health Model A/ })).toBeInTheDocument();
    expect(screen.queryByText('Loading options...')).not.toBeInTheDocument();
  });

  it('clears stale health models while loading an externally selected subscription', async () => {
    const user = userEvent.setup();
    const healthModelsResponse = new Subject<Array<{ text: string; value: string; dataPlaneUri: string }>>();
    const getSubscriptions = jest.fn().mockResolvedValue([
      { text: 'Subscription A', value: 'sub-a' },
      { text: 'Subscription B', value: 'sub-b' },
    ]);
    const getHealthModels = jest
      .fn()
      .mockResolvedValueOnce([
        {
          text: 'Health Model A',
          value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-a',
          dataPlaneUri: 'https://hm-a.data.cloudhealth.azure.com',
        },
      ])
      .mockReturnValueOnce(firstValueFrom(healthModelsResponse));
    const datasource = createMockDatasource({ getSubscriptions, getHealthModels });
    const onChange = jest.fn();
    const setError = jest.fn();
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: undefined,
      azureHealthModels: {},
    });
    const { rerender } = render(
      <HealthModelsQueryEditor
        query={query}
        datasource={datasource}
        subscriptionId="sub-a"
        onChange={onChange}
        setError={setError}
      />
    );

    await user.click(screen.getByRole('combobox', { name: 'Azure Monitor Health Model' }));
    expect(await screen.findByRole('option', { name: /Health Model A/ })).toBeInTheDocument();
    await waitFor(() =>
      expect(onChange).toHaveBeenCalledWith(
        expect.objectContaining({
          subscription: 'sub-a',
          azureHealthModels: expect.objectContaining({
            healthModelResourceId: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-a',
            dataPlaneUri: 'https://hm-a.data.cloudhealth.azure.com',
          }),
        })
      )
    );
    await user.keyboard('{Escape}');
    onChange.mockClear();

    rerender(
      <HealthModelsQueryEditor
        query={query}
        datasource={datasource}
        subscriptionId="sub-b"
        onChange={onChange}
        setError={setError}
      />
    );

    await waitFor(() => expect(getHealthModels).toHaveBeenCalledWith('sub-b'));
    await user.click(screen.getByRole('combobox', { name: 'Azure Monitor Health Model' }));

    expect(await screen.findByText('Loading options...')).toBeInTheDocument();
    expect(screen.queryByRole('option', { name: /Health Model A/ })).not.toBeInTheDocument();
    expect(onChange).not.toHaveBeenCalled();

    await act(async () => {
      healthModelsResponse.next([
        {
          text: 'Health Model B',
          value: '/subscriptions/sub-b/providers/Microsoft.CloudHealth/healthmodels/hm-b',
          dataPlaneUri: 'https://hm-b.data.cloudhealth.azure.com',
        },
      ]);
    });

    expect(await screen.findByRole('option', { name: /Health Model B/ })).toBeInTheDocument();
    await waitFor(() =>
      expect(onChange).toHaveBeenCalledWith(
        expect.objectContaining({
          subscription: 'sub-b',
          azureHealthModels: expect.objectContaining({
            healthModelResourceId: '/subscriptions/sub-b/providers/Microsoft.CloudHealth/healthmodels/hm-b',
            dataPlaneUri: 'https://hm-b.data.cloudhealth.azure.com',
          }),
        })
      )
    );
  });

  it('auto-selects the first health model after loading when the query has no selected model', async () => {
    const getSubscriptions = jest.fn().mockResolvedValue([{ text: 'Subscription A', value: 'sub-a' }]);
    const getHealthModels = jest.fn().mockResolvedValue([
      {
        text: 'Health Model 1',
        value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-1',
        dataPlaneUri: 'https://hm-1.data.cloudhealth.azure.com',
      },
      { text: 'Health Model 2', value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-2' },
    ]);
    const datasource = createMockDatasource({ getSubscriptions, getHealthModels });
    const onChange = jest.fn();
    const setError = jest.fn();
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
    });
    query.azureHealthModels = {};

    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={onChange} setError={setError} />);

    await waitFor(() => expect(getSubscriptions).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(getHealthModels).toHaveBeenCalledWith('sub-a'));
    await waitFor(() =>
      expect(onChange).toHaveBeenCalledWith(
        expect.objectContaining({
          subscription: 'sub-a',
          azureHealthModels: expect.objectContaining({
            healthModelResourceId: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-1',
            dataPlaneUri: 'https://hm-1.data.cloudhealth.azure.com',
            queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
          }),
        })
      )
    );
  });

  it('defaults query type to snapshot when a health model is already selected and no type exists', async () => {
    const getSubscriptions = jest.fn().mockResolvedValue([{ text: 'Subscription A', value: 'sub-a' }]);
    const getHealthModels = jest.fn().mockResolvedValue([
      { text: 'Health Model 1', value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-1' },
      { text: 'Health Model 2', value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-2' },
    ]);
    const datasource = createMockDatasource({ getSubscriptions, getHealthModels });
    const onChange = jest.fn();
    const setError = jest.fn();
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
    });
    query.azureHealthModels = {
      healthModelResourceId: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-2',
    };

    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={onChange} setError={setError} />);

    await waitFor(() => expect(getHealthModels).toHaveBeenCalledWith('sub-a'));
    await waitFor(() =>
      expect(onChange).toHaveBeenCalledWith(
        expect.objectContaining({
          queryType: AzureQueryType.AzureHealthModels,
          azureHealthModels: expect.objectContaining({
            healthModelResourceId: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-2',
            queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
          }),
        })
      )
    );
  });

  it.each([
    {
      name: 'preserves an unset entity selection until choosing an entity',
      entityName: undefined,
      expectedLabel: 'All entities',
      select: 'Alpha',
      expectedEntityName: 'alpha-entity',
    },
    {
      name: 'preserves All entities until choosing an entity',
      entityName: '',
      expectedLabel: 'All entities',
      select: 'Alpha',
      expectedEntityName: 'alpha-entity',
    },
    {
      name: 'preserves the selected entity until choosing All entities',
      entityName: 'zulu-entity',
      expectedLabel: 'Zulu',
      select: 'All entities',
      expectedEntityName: '',
    },
  ])('$name', async ({ entityName, expectedLabel, select, expectedEntityName }) => {
    const datasource = createMockDatasource({
      getHealthModels: jest.fn().mockResolvedValue([{ text: 'Model A', value: modelID }]),
      getHealthModelEntityOptions: jest.fn().mockResolvedValue([
        { text: 'Zulu', value: 'zulu-entity' },
        { text: 'Alpha', value: 'alpha-entity' },
      ]),
    });
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
        entityName,
      },
    });
    const onChange = jest.fn();
    const setError = jest.fn();
    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={onChange} setError={setError} />);

    await waitFor(() => expect(setError).toHaveBeenCalledWith('health-models-entities', undefined));
    expect(datasource.getHealthModelEntityOptions).toHaveBeenCalledWith(modelID, undefined);
    const entityPicker = screen.getByRole('combobox', { name: 'Azure Monitor Health Models entity' });
    expect(entityPicker).toHaveValue(expectedLabel);
    expect(onChange).not.toHaveBeenCalled();

    await selectOptionInTest(entityPicker, select);
    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining({
        azureHealthModels: expect.objectContaining({
          healthModelResourceId: modelID,
          queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
          entityName: expectedEntityName,
        }),
      })
    );
  });

  it.each([
    {
      name: 'retains entity options while refreshing the time range for the same model',
      nextModelID: modelID,
      nextTimestamp: '2026-11-24T23:01:00.000Z',
      expectedPreviousOptions: 1,
    },
    {
      name: 'clears entity options while loading another model',
      nextModelID: `${modelID}-other`,
      nextTimestamp: '2026-11-24T23:00:00.000Z',
      expectedPreviousOptions: 0,
    },
  ])('$name', async ({ nextModelID, nextTimestamp, expectedPreviousOptions }) => {
    const user = userEvent.setup();
    const entitiesResponse = new Subject<Array<{ text: string; value: string }>>();
    const getHealthModelEntityOptions = jest
      .fn()
      .mockResolvedValueOnce([{ text: 'Previous root', value: 'root' }])
      .mockReturnValueOnce(firstValueFrom(entitiesResponse));
    const datasource = createMockDatasource({
      getHealthModels: jest.fn().mockResolvedValue([{ text: 'Model A', value: modelID }]),
      getHealthModelEntityOptions,
    });
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
      },
    });
    const from = dateTime('2026-11-24T22:00:00Z');
    const to = dateTime('2026-11-24T23:00:00Z');
    const range = { from, to, raw: { from: 'now-1h', to: 'now' } };
    const onChange = jest.fn();
    const setError = jest.fn();
    const { rerender } = render(
      <HealthModelsQueryEditor
        query={query}
        datasource={datasource}
        range={range}
        onChange={onChange}
        setError={setError}
      />
    );
    await waitFor(() => expect(setError).toHaveBeenCalledWith('health-models-entities', undefined));
    expect(getHealthModelEntityOptions).toHaveBeenNthCalledWith(1, modelID, '2026-11-24T23:00:00.000Z');
    onChange.mockClear();

    rerender(
      <HealthModelsQueryEditor
        query={{ ...query, azureHealthModels: { ...query.azureHealthModels, healthModelResourceId: nextModelID } }}
        datasource={datasource}
        range={{ ...range, to: dateTime(nextTimestamp) }}
        onChange={onChange}
        setError={setError}
      />
    );
    await waitFor(() => expect(getHealthModelEntityOptions).toHaveBeenCalledTimes(2));
    expect(getHealthModelEntityOptions).toHaveBeenNthCalledWith(2, nextModelID, nextTimestamp);
    await user.click(screen.getByRole('combobox', { name: 'Azure Monitor Health Models entity' }));
    expect(screen.queryAllByRole('option', { name: /Previous root/ })).toHaveLength(expectedPreviousOptions);
    expect(onChange).not.toHaveBeenCalled();

    await act(async () => {
      entitiesResponse.next([{ text: 'Updated root', value: 'updated-root' }]);
    });
    expect(await screen.findByRole('option', { name: /Updated root/ })).toBeInTheDocument();
  });

  it.each(['hm-2', 'missing-model'])('does not overwrite the selected health model (%s)', async (modelName) => {
    const user = userEvent.setup();
    const getSubscriptions = jest.fn().mockResolvedValue([{ text: 'Subscription A', value: 'sub-a' }]);
    const getHealthModels = jest.fn().mockResolvedValue([
      { text: 'Health Model 1', value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-1' },
      { text: 'Health Model 2', value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-2' },
    ]);
    const datasource = createMockDatasource({ getSubscriptions, getHealthModels });
    const onChange = jest.fn();
    const setError = jest.fn();
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
    });
    query.azureHealthModels = {
      healthModelResourceId: `/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/${modelName}`,
      queryType: AzureHealthModelsQueryType.EntityHealthHistory,
    };

    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={onChange} setError={setError} />);

    await waitFor(() => expect(getHealthModels).toHaveBeenCalledWith('sub-a'));
    await user.click(screen.getByRole('combobox', { name: 'Azure Monitor Health Model' }));
    expect(await screen.findByRole('option', { name: /Health Model 1/ })).toBeInTheDocument();
    expect(onChange).not.toHaveBeenCalled();
  });

  it('surfaces health model fetch errors through setError', async () => {
    const getSubscriptions = jest.fn().mockResolvedValue([{ text: 'Subscription A', value: 'sub-a' }]);
    const healthModelError = new Error('Failed to fetch health models');
    const getHealthModels = jest.fn().mockRejectedValue(healthModelError);
    const datasource = createMockDatasource({ getSubscriptions, getHealthModels });
    const setError = jest.fn();
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
    });
    query.azureHealthModels = {};

    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={jest.fn()} setError={setError} />);

    await waitFor(() => expect(getHealthModels).toHaveBeenCalledWith('sub-a'));
    await waitFor(() => expect(setError).toHaveBeenCalledWith('health-models-list', healthModelError));
  });

  it('surfaces entity fetch errors without changing the selected entity', async () => {
    const entityError = new Error('Failed to fetch entities');
    const datasource = createMockDatasource({
      getHealthModels: jest.fn().mockResolvedValue([{ text: 'Model A', value: modelID }]),
      getHealthModelEntityOptions: jest.fn().mockRejectedValue(entityError),
    });
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        queryType: AzureHealthModelsQueryType.EntityHealthSnapshot,
        entityName: 'selected-entity',
      },
    });
    const onChange = jest.fn();
    const setError = jest.fn();

    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={onChange} setError={setError} />);

    await waitFor(() => expect(setError).toHaveBeenCalledWith('health-models-entities', entityError));
    expect(onChange).not.toHaveBeenCalled();
  });

  it.each([
    { label: 'Entity Health Snapshot', queryType: AzureHealthModelsQueryType.EntityHealthSnapshot },
    { label: 'Entity Health History', queryType: AzureHealthModelsQueryType.EntityHealthHistory },
  ])('selects $label', async ({ label, queryType }) => {
    const getSubscriptions = jest.fn().mockResolvedValue([{ text: 'Subscription A', value: 'sub-a' }]);
    const getHealthModels = jest.fn().mockResolvedValue([
      { text: 'Health Model 1', value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-1' },
      { text: 'Health Model 2', value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-2' },
    ]);
    const datasource = createMockDatasource({ getSubscriptions, getHealthModels });
    const onChange = jest.fn();
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
    });
    query.azureHealthModels = {
      healthModelResourceId: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-1',
    };

    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={onChange} setError={jest.fn()} />);

    await waitFor(() => expect(getHealthModels).toHaveBeenCalledWith('sub-a'));
    const queryTypeSelect = await screen.findByRole('combobox', { name: /Health Models query type/i });
    await selectOptionInTest(queryTypeSelect, label);

    await waitFor(() =>
      expect(onChange).toHaveBeenCalledWith(
        expect.objectContaining({
          queryType: AzureQueryType.AzureHealthModels,
          azureHealthModels: expect.objectContaining({
            healthModelResourceId: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-1',
            queryType,
          }),
        })
      )
    );
  });
});
