import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { firstValueFrom, Subject } from 'rxjs';

import { mockComboboxRect } from '@grafana/test-utils';

import { AzureHealthModelsResultFormat, AzureQueryType } from '../../dataquery';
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
        { text: 'Model A', value: modelID },
        { text: 'Model B', value: otherModelID },
      ]),
    });
    const query = createMockQuery({
      queryType: AzureQueryType.AzureHealthModels,
      subscription: 'sub-a',
      azureHealthModels: {
        healthModelResourceId: modelID,
        resultFormat: AzureHealthModelsResultFormat.TimeSeries,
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
    expect(updated.azureHealthModels.resultFormat).toBe(AzureHealthModelsResultFormat.TimeSeries);
    if (selection === 'model') {
      expect(updated.azureHealthModels.healthModelResourceId).toBe(otherModelID);
    } else {
      expect(updated.subscription).toBe('sub-b');
      expect(updated.azureHealthModels.healthModelResourceId).toBeUndefined();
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
    const healthModelsResponse = new Subject<Array<{ text: string; value: string }>>();
    const getSubscriptions = jest.fn().mockResolvedValue([
      { text: 'Subscription A', value: 'sub-a' },
      { text: 'Subscription B', value: 'sub-b' },
    ]);
    const getHealthModels = jest
      .fn()
      .mockResolvedValueOnce([
        { text: 'Health Model A', value: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-a' },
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
        { text: 'Health Model B', value: '/subscriptions/sub-b/providers/Microsoft.CloudHealth/healthmodels/hm-b' },
      ]);
    });

    expect(await screen.findByRole('option', { name: /Health Model B/ })).toBeInTheDocument();
    await waitFor(() =>
      expect(onChange).toHaveBeenCalledWith(
        expect.objectContaining({
          subscription: 'sub-b',
          azureHealthModels: expect.objectContaining({
            healthModelResourceId: '/subscriptions/sub-b/providers/Microsoft.CloudHealth/healthmodels/hm-b',
          }),
        })
      )
    );
  });

  it('auto-selects the first health model after loading when the query has no selected model', async () => {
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
            resultFormat: AzureHealthModelsResultFormat.ModelGraph,
          }),
        })
      )
    );
  });

  it('shows the snapshot format for a saved query without a format without rewriting the query', async () => {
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
    expect(screen.getByRole('combobox', { name: 'Azure Monitor Health Models format' })).toHaveValue(
      'Health Model Snapshot'
    );
    expect(onChange).not.toHaveBeenCalled();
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
      resultFormat: AzureHealthModelsResultFormat.TimeSeries,
    };

    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={onChange} setError={setError} />);

    await waitFor(() => expect(getHealthModels).toHaveBeenCalledWith('sub-a'));
    await user.click(screen.getByRole('combobox', { name: 'Azure Monitor Health Model' }));
    expect(await screen.findByRole('option', { name: /Health Model 1/ })).toBeInTheDocument();
    expect(screen.getByRole('combobox', { name: 'Azure Monitor Health Models format' })).toHaveValue(
      'Health Model Entity History'
    );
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

  it.each([
    {
      format: AzureHealthModelsResultFormat.TimeSeries,
      label: 'Health Model Entity History',
      saved: AzureHealthModelsResultFormat.ModelGraph,
    },
    {
      format: AzureHealthModelsResultFormat.ModelGraph,
      label: 'Health Model Snapshot',
      saved: AzureHealthModelsResultFormat.TimeSeries,
    },
  ])('updates the format when selecting $label', async ({ format, label, saved }) => {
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
      resultFormat: saved,
    };

    render(<HealthModelsQueryEditor query={query} datasource={datasource} onChange={onChange} setError={jest.fn()} />);

    await waitFor(() => expect(getHealthModels).toHaveBeenCalledWith('sub-a'));
    const formatSelect = await screen.findByRole('combobox', { name: 'Azure Monitor Health Models format' });
    await selectOptionInTest(formatSelect, label);

    await waitFor(() =>
      expect(onChange).toHaveBeenCalledWith(
        expect.objectContaining({
          queryType: AzureQueryType.AzureHealthModels,
          azureHealthModels: expect.objectContaining({
            healthModelResourceId: '/subscriptions/sub-a/providers/Microsoft.CloudHealth/healthmodels/hm-1',
            resultFormat: format,
          }),
        })
      )
    );
  });

  it('disables the format selector until a model is selected', async () => {
    const datasource = createMockDatasource({
      getSubscriptions: jest.fn().mockResolvedValue([{ text: 'Subscription A', value: 'sub-a' }]),
      getHealthModels: jest.fn().mockResolvedValue([]),
    });
    render(
      <HealthModelsQueryEditor
        query={createMockQuery({
          queryType: AzureQueryType.AzureHealthModels,
          subscription: 'sub-a',
          azureHealthModels: {},
        })}
        datasource={datasource}
        onChange={jest.fn()}
        setError={jest.fn()}
      />
    );

    await waitFor(() => expect(datasource.getHealthModels).toHaveBeenCalledWith('sub-a'));
    expect(screen.getByRole('combobox', { name: 'Azure Monitor Health Models format' })).toBeDisabled();
  });

  it.each([
    { field: 'subscription', label: 'Azure Monitor Health Models subscription' },
    { field: 'model', label: 'Azure Monitor Health Model' },
  ])('offers template variables in the $field field', async ({ field, label }) => {
    const datasource = createMockDatasource({
      getSubscriptions: jest.fn().mockResolvedValue([{ text: 'Subscription A', value: 'sub-a' }]),
      getHealthModels: jest.fn().mockResolvedValue([{ text: 'Model A', value: modelID }]),
    });
    const onChange = jest.fn();
    render(
      <HealthModelsQueryEditor
        query={createMockQuery({
          queryType: AzureQueryType.AzureHealthModels,
          subscription: 'sub-a',
          azureHealthModels: { healthModelResourceId: modelID, resultFormat: AzureHealthModelsResultFormat.TimeSeries },
        })}
        datasource={datasource}
        onChange={onChange}
        setError={jest.fn()}
        variableOptionGroup={{ label: 'Template Variables', options: [{ label: '$selected', value: '$selected' }] }}
      />
    );

    await waitFor(() => expect(datasource.getHealthModels).toHaveBeenCalledWith('sub-a'));
    await selectOptionInTest(screen.getByRole('combobox', { name: label }), '$selected');

    expect(onChange).toHaveBeenLastCalledWith(
      expect.objectContaining(
        field === 'subscription'
          ? {
              subscription: '$selected',
              azureHealthModels: expect.objectContaining({ healthModelResourceId: undefined }),
            }
          : {
              azureHealthModels: expect.objectContaining({
                healthModelResourceId: '$selected',
                resultFormat: AzureHealthModelsResultFormat.TimeSeries,
              }),
            }
      )
    );
  });
});
