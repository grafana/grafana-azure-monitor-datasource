import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { omit } from 'lodash';

import { selectors as e2eSelectors } from '@grafana/e2e-selectors';
import { config } from '@grafana/runtime';
import { mockComboboxRect } from '@grafana/test-utils';

import { type AzureMonitorResource } from '../../dataquery';
import type Datasource from '../../datasource';
import { selectors } from '../../e2e/selectors';
import createMockDatasource, { createMockLocations, createMockMetricsNamespaces } from '../../mocks/datasource';
import { createMockInstanceSetttings } from '../../mocks/instanceSettings';
import {
  createMockResourceGroupsBySubscription,
  createMockSubscriptions,
  mockResourcesByResourceGroup,
  mockSearchResults,
} from '../../mocks/resourcePickerRows';
import { type DeepPartial } from '../../mocks/utils';
import ResourcePickerData, { type ResourcePickerQueryType } from '../../resourcePicker/resourcePickerData';
import AdvancedResourcePicker from '../MetricsQueryEditor/AdvancedResourcePicker';

import ResourcePicker, { RECENT_RESOURCES_KEY } from './ResourcePicker';
import { type ResourceRowGroup, ResourceRowType } from './types';

jest.mock('@grafana/runtime', () => ({
  ...jest.requireActual('@grafana/runtime'),
  getTemplateSrv: () => ({
    replace: (val: string) => {
      return val;
    },
  }),
  config: {
    featureToggles: {
      azureResourcePickerUpdates: true,
    },
  },
}));

const noResourceURI = '';
const singleSubscriptionSelectionURI = '/subscriptions/def-456';
const singleResourceGroupSelectionURI = '/subscriptions/def-456/resourceGroups/dev-3';
const singleResourceSelectionURI =
  '/subscriptions/def-456/resourceGroups/dev-3/providers/Microsoft.Compute/virtualMachines/db-server';

const noop = () => {};
function createMockResourcePickerData(
  preserveImplementation?: string[],
  datasourceOverrides?: DeepPartial<Datasource>
) {
  const mockDatasource = createMockDatasource(datasourceOverrides);
  const mockResourcePicker = new ResourcePickerData(
    createMockInstanceSetttings(),
    mockDatasource.azureMonitorDatasource,
    mockDatasource.azureResourceGraphDatasource
  );

  const mockFunctions = omit(
    {
      getSubscriptions: jest.fn().mockResolvedValue(createMockSubscriptions()),
      getResourceGroupsBySubscriptionId: jest.fn().mockResolvedValue(createMockResourceGroupsBySubscription()),
      getResourcesForResourceGroup: jest.fn().mockResolvedValue(mockResourcesByResourceGroup()),
      getResourceURIFromWorkspace: jest.fn().mockReturnValue(''),
      getResourceURIDisplayProperties: jest.fn().mockResolvedValue({}),
      search: jest.fn().mockResolvedValue(mockSearchResults()),
    },
    preserveImplementation || []
  );

  return Object.assign(mockResourcePicker, mockFunctions);
}

const queryType: ResourcePickerQueryType = 'logs';
const resourcePickerData = createMockResourcePickerData();
const defaultProps = {
  templateVariables: [],
  resources: [],
  resourcePickerData,
  datasource: createMockDatasource({
    resourcePickerData,
    getSubscriptions: jest
      .fn()
      .mockResolvedValue(createMockSubscriptions().map((sub) => ({ text: sub.name, value: sub.id }))),
    getLocations: jest.fn().mockResolvedValue(createMockLocations()),
    getMetricNamespaces: jest.fn().mockResolvedValue(createMockMetricsNamespaces()),
  }),
  onCancel: noop,
  onApply: noop,
  selectableEntryTypes: [
    ResourceRowType.Subscription,
    ResourceRowType.ResourceGroup,
    ResourceRowType.Resource,
    ResourceRowType.Variable,
  ],
  queryType,
  disableRow: jest.fn(),
  renderAdvanced: jest.fn(),
};

describe('AzureMonitor ResourcePicker', () => {
  beforeEach(() => {
    window.HTMLElement.prototype.scrollIntoView = jest.fn();
    config.featureToggles.azureResourcePickerUpdates = false;
  });
  it('should pre-load subscriptions when there is no existing selection', async () => {
    render(<ResourcePicker {...defaultProps} resources={[noResourceURI]} />);
    const subscriptionCheckbox = await screen.findByLabelText('Primary Subscription');
    expect(subscriptionCheckbox).toBeInTheDocument();
    expect(subscriptionCheckbox).not.toBeChecked();
    const uncheckedCheckboxes = await screen.findAllByRole('checkbox', { checked: false });
    expect(uncheckedCheckboxes.length).toBe(3);
  });

  it('should show a subscription as selected if there is one saved', async () => {
    render(<ResourcePicker {...defaultProps} resources={[singleSubscriptionSelectionURI]} />);
    await waitFor(() => {
      expect(screen.getAllByLabelText('Dev Subscription')).toHaveLength(2);
    });
    const subscriptionCheckboxes = await screen.findAllByLabelText('Dev Subscription');
    expect(subscriptionCheckboxes[0]).toBeChecked();
    expect(subscriptionCheckboxes[1]).toBeChecked();
  });

  it('should show a resourceGroup as selected if there is one saved', async () => {
    render(<ResourcePicker {...defaultProps} resources={[singleResourceGroupSelectionURI]} />);
    await waitFor(() => {
      expect(screen.getAllByLabelText('A Great Resource Group')).toHaveLength(2);
    });
    const resourceGroupCheckboxes = await screen.findAllByLabelText('A Great Resource Group');
    expect(resourceGroupCheckboxes[0]).toBeChecked();
    expect(resourceGroupCheckboxes[1]).toBeChecked();
  });

  it('should show scroll down to a resource and mark it as selected if there is one saved', async () => {
    render(<ResourcePicker {...defaultProps} resources={[singleResourceSelectionURI]} />);
    await waitFor(() => {
      expect(screen.queryByText('Loading...')).not.toBeInTheDocument();
    });
    await waitFor(() => {
      expect(screen.getAllByLabelText('db-server')).toHaveLength(2);
    });
    const resourceCheckboxes = await screen.findAllByLabelText('db-server');
    expect(resourceCheckboxes[0]).toBeChecked();
    expect(resourceCheckboxes[1]).toBeChecked();
  });

  it('opens the selected nested resources', async () => {
    render(<ResourcePicker {...defaultProps} resources={[singleResourceSelectionURI]} />);
    const collapseSubscriptionBtn = await screen.findByLabelText('Collapse Dev Subscription');
    expect(collapseSubscriptionBtn).toBeInTheDocument();
    const collapseResourceGroupBtn = await screen.findByLabelText('Collapse A Great Resource Group');
    expect(collapseResourceGroupBtn).toBeInTheDocument();
  });

  it('scrolls down to the selected resource', async () => {
    render(<ResourcePicker {...defaultProps} resources={[singleResourceSelectionURI]} />);
    await screen.findByLabelText('Collapse A Great Resource Group');
    expect(window.HTMLElement.prototype.scrollIntoView).toBeCalledTimes(1);
  });

  it('should be able to expand a subscription when clicked and reveal resource groups', async () => {
    render(<ResourcePicker {...defaultProps} />);
    const expandSubscriptionButton = await screen.findByLabelText('Expand Primary Subscription');
    expect(expandSubscriptionButton).toBeInTheDocument();
    expect(screen.queryByLabelText('A Great Resource Group')).not.toBeInTheDocument();
    await userEvent.click(expandSubscriptionButton);
    expect(await screen.findByLabelText('A Great Resource Group')).toBeInTheDocument();
  });

  it('should call onApply with a new subscription uri when a user clicks on the checkbox in the row', async () => {
    const onApply = jest.fn();
    render(<ResourcePicker {...defaultProps} onApply={onApply} />);
    const subscriptionCheckbox = await screen.findByLabelText('Primary Subscription');
    expect(subscriptionCheckbox).toBeInTheDocument();
    expect(subscriptionCheckbox).not.toBeChecked();
    await userEvent.click(subscriptionCheckbox);
    const applyButton = screen.getByRole('button', { name: 'Apply' });
    expect(applyButton).toBeEnabled();
    await userEvent.click(applyButton);
    expect(onApply).toBeCalledTimes(1);
    expect(onApply).toHaveBeenCalledWith(['/subscriptions/def-123']);
  });

  it('should call onApply removing an element', async () => {
    const onApply = jest.fn();
    render(<ResourcePicker {...defaultProps} resources={['/subscriptions/def-123']} onApply={onApply} />);
    await waitFor(() => {
      expect(screen.getAllByLabelText('Primary Subscription')).toHaveLength(2);
    });
    const subscriptionCheckbox = await screen.findAllByLabelText('Primary Subscription');
    expect(subscriptionCheckbox.at(0)).toBeChecked();
    await userEvent.click(subscriptionCheckbox.at(0)!);
    const applyButton = screen.getByRole('button', { name: 'Apply' });
    await userEvent.click(applyButton);
    expect(onApply).toBeCalledTimes(1);
    expect(onApply).toHaveBeenCalledWith([]);
  });

  it('should call onApply removing an element ignoring the case', async () => {
    const onApply = jest.fn();
    render(
      <ResourcePicker {...defaultProps} resources={['/subscriptions/def-456/resourceGroups/DEV-3']} onApply={onApply} />
    );
    await waitFor(() => {
      expect(screen.getAllByLabelText('A Great Resource Group')).toHaveLength(2);
    });
    const subscriptionCheckbox = await screen.findAllByLabelText('A Great Resource Group');
    expect(subscriptionCheckbox.at(0)).toBeChecked();
    await userEvent.click(subscriptionCheckbox.at(0)!);
    const applyButton = screen.getByRole('button', { name: 'Apply' });
    await userEvent.click(applyButton);
    expect(onApply).toBeCalledTimes(1);
    expect(onApply).toHaveBeenCalledWith([]);
  });

  it('should call onApply with a new resource when a user clicks on the checkbox in the row', async () => {
    const onApply = jest.fn();
    render(<ResourcePicker {...defaultProps} queryType={'metrics'} onApply={onApply} resources={[]} />);

    const subscriptionButton = await screen.findByRole('button', { name: 'Expand Primary Subscription' });
    expect(subscriptionButton).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Expand A Great Resource Group' })).not.toBeInTheDocument();
    await userEvent.click(subscriptionButton);

    const resourceGroupButton = await screen.findByRole('button', { name: 'Expand A Great Resource Group' });
    await userEvent.click(resourceGroupButton);
    const checkbox = await screen.findByLabelText('web-server');
    await userEvent.click(checkbox);
    expect(checkbox).toBeChecked();
    const applyButton = screen.getByRole('button', { name: 'Apply' });
    await userEvent.click(applyButton);

    expect(onApply).toBeCalledTimes(1);
    expect(onApply).toHaveBeenCalledWith([
      {
        metricNamespace: 'Microsoft.Compute/virtualMachines',
        region: 'northeurope',
        resourceGroup: 'dev-3',
        resourceName: 'web-server',
        subscription: 'def-456',
      },
    ]);
  });

  it('should call onApply removing a resource element', async () => {
    const onApply = jest.fn();
    render(
      <ResourcePicker
        {...defaultProps}
        onApply={onApply}
        resources={[
          {
            metricNamespace: 'Microsoft.Compute/virtualMachines',
            region: 'northeurope',
            resourceGroup: 'dev-3',
            resourceName: 'web-server',
            subscription: 'def-456',
          },
        ]}
      />
    );
    await waitFor(() => {
      expect(screen.queryByText('Loading...')).not.toBeInTheDocument();
    });
    await waitFor(() => {
      expect(screen.getAllByLabelText('web-server')).toHaveLength(2);
    });
    const checkbox = await screen.findAllByLabelText('web-server');
    expect(checkbox.at(0)).toBeChecked();
    await userEvent.click(checkbox.at(0)!);
    const applyButton = screen.getByRole('button', { name: 'Apply' });
    await userEvent.click(applyButton);
    expect(onApply).toBeCalledTimes(1);
    expect(onApply).toHaveBeenCalledWith([]);
  });

  it('renders a search field which show search results when there are results', async () => {
    render(<ResourcePicker {...defaultProps} />);
    const searchRow1 = screen.queryByLabelText('search-result');
    expect(searchRow1).not.toBeInTheDocument();

    const searchField = await screen.findByLabelText('Resource search');
    expect(searchField).toBeInTheDocument();

    await userEvent.type(searchField, 'sea');

    const searchRow2 = await screen.findByLabelText('search-result');
    expect(searchRow2).toBeInTheDocument();
  });

  it('renders no results if there are no search results', async () => {
    const rpd = createMockResourcePickerData();
    rpd.search = jest.fn().mockResolvedValue([]);

    render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

    const searchField = await screen.findByLabelText('Resource search');
    expect(searchField).toBeInTheDocument();

    await userEvent.type(searchField, 'some search that has no results');

    const noResults = await screen.findByRole('cell', { name: 'No resources found' });
    expect(noResults).toBeInTheDocument();
  });

  describe('search results live region', () => {
    it('is rendered empty before a search so screen readers pick up later changes', async () => {
      render(<ResourcePicker {...defaultProps} />);
      await screen.findByLabelText('Primary Subscription');

      const status = screen.getByRole('status');
      expect(status).toHaveAttribute('aria-live', 'polite');
      expect(status).toBeEmptyDOMElement();
    });

    it('announces the number of search results', async () => {
      render(<ResourcePicker {...defaultProps} />);

      await userEvent.type(await screen.findByLabelText('Resource search'), 'sea');

      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('1 resource found'));
    });

    it('uses the plural form for more than one result', async () => {
      const rpd = createMockResourcePickerData();
      rpd.search = jest
        .fn()
        .mockResolvedValue([
          ...mockSearchResults(),
          { ...mockSearchResults()[0], id: 'search-result-2', uri: `${mockSearchResults()[0].uri}-2` },
        ]);

      render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

      await userEvent.type(await screen.findByLabelText('Resource search'), 'sea');

      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('2 resources found'));
    });

    it('announces when there are no search results', async () => {
      const rpd = createMockResourcePickerData();
      rpd.search = jest.fn().mockResolvedValue([]);

      render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

      await userEvent.type(await screen.findByLabelText('Resource search'), 'some search that has no results');

      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('No resources found'));
    });

    it('announces when the results are capped at the result limit', async () => {
      const rpd = createMockResourcePickerData();
      rpd.resultLimit = 1;

      render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

      await userEvent.type(await screen.findByLabelText('Resource search'), 'sea');

      await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('Showing first 1 results'));
    });

    it('clears the announcement while a new search runs and when the search is cleared', async () => {
      const rpd = createMockResourcePickerData();
      let resolveSecondSearch: (value: ResourceRowGroup) => void = () => {};
      rpd.search = jest
        .fn()
        .mockResolvedValueOnce(mockSearchResults())
        .mockImplementationOnce(() => new Promise((resolve) => (resolveSecondSearch = resolve)));

      render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

      const searchField = await screen.findByLabelText('Resource search');
      const status = screen.getByRole('status');

      await userEvent.type(searchField, 'sea');
      await waitFor(() => expect(status).toHaveTextContent('1 resource found'));

      // Same result count as before: emptying the region first makes the screen reader announce it again
      await userEvent.type(searchField, 'r');
      await waitFor(() => expect(status).toBeEmptyDOMElement());
      resolveSecondSearch(mockSearchResults());
      await waitFor(() => expect(status).toHaveTextContent('1 resource found'));

      await userEvent.clear(searchField);
      await waitFor(() => expect(status).toBeEmptyDOMElement());
    });

    it('renders a new announcement node when a later search returns the same result immediately', async () => {
      // Immediately resolved searches let React batch the reset with the new text, so the
      // announcement must still change the DOM for screen readers to read it again
      const rpd = createMockResourcePickerData();
      render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

      const searchField = await screen.findByLabelText('Resource search');
      const status = screen.getByRole('status');

      await userEvent.type(searchField, 'sea');
      const firstAnnouncement = await within(status).findByText('1 resource found');

      await userEvent.type(searchField, 'r');
      await waitFor(() => expect(rpd.search).toHaveBeenCalledTimes(2));
      await waitFor(() => expect(within(status).getByText('1 resource found')).not.toBe(firstAnnouncement));
    });

    it('does not announce results of a search that a newer search replaced', async () => {
      const rpd = createMockResourcePickerData();
      let resolveFirstSearch: (value: ResourceRowGroup) => void = () => {};
      let resolveSecondSearch: (value: ResourceRowGroup) => void = () => {};
      rpd.search = jest
        .fn()
        .mockImplementationOnce(() => new Promise((resolve) => (resolveFirstSearch = resolve)))
        .mockImplementationOnce(() => new Promise((resolve) => (resolveSecondSearch = resolve)));

      render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

      const searchField = await screen.findByLabelText('Resource search');
      const status = screen.getByRole('status');

      await userEvent.type(searchField, 'sea');
      await waitFor(() => expect(rpd.search).toHaveBeenCalledTimes(1));
      await userEvent.type(searchField, 'rch');
      await waitFor(() => expect(rpd.search).toHaveBeenCalledTimes(2));

      // The newer search finishes first, then the older one returns no results
      resolveSecondSearch(mockSearchResults());
      await waitFor(() => expect(status).toHaveTextContent('1 resource found'));
      await act(async () => resolveFirstSearch([]));

      expect(status).toHaveTextContent('1 resource found');
    });

    describe('with the tabbed picker and filters', () => {
      beforeAll(() => {
        mockComboboxRect();
      });
      beforeEach(() => {
        config.featureToggles.azureResourcePickerUpdates = true;
        window.localStorage.clear();
      });

      it('announces the number of subscriptions after a filter change, replacing the search result', async () => {
        const user = userEvent.setup();
        render(<ResourcePicker {...defaultProps} resourcePickerData={createMockResourcePickerData()} />);

        await user.type(await screen.findByLabelText('Resource search'), 'sea');
        await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('1 resource found'));

        await user.click(
          await screen.findByTestId(selectors.components.queryEditor.resourcePicker.filters.location.input)
        );
        await user.click(await screen.findByRole('option', { name: 'North Europe' }));

        await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('3 subscriptions found'));
      });

      it('announces when a filter change finds nothing', async () => {
        const user = userEvent.setup();
        const rpd = createMockResourcePickerData();
        rpd.getSubscriptions = jest.fn().mockResolvedValue([]);
        render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

        await user.click(
          await screen.findByTestId(selectors.components.queryEditor.resourcePicker.filters.location.input)
        );
        await user.click(await screen.findByRole('option', { name: 'North Europe' }));

        await waitFor(() => expect(screen.getByRole('status')).toHaveTextContent('No resources found'));
      });

      it('keeps the live region mounted on the Recent tab and drops a search that finishes there', async () => {
        const rpd = createMockResourcePickerData();
        let resolveSearch: (value: ResourceRowGroup) => void = () => {};
        rpd.search = jest.fn().mockImplementationOnce(() => new Promise((resolve) => (resolveSearch = resolve)));

        render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

        const status = screen.getByRole('status');
        await userEvent.type(await screen.findByLabelText('Resource search'), 'sea');
        await waitFor(() => expect(rpd.search).toHaveBeenCalledTimes(1));

        await userEvent.click(await screen.findByTestId(e2eSelectors.components.Tab.title('Recent')));
        expect(screen.getByRole('status')).toBe(status);

        await act(async () => resolveSearch(mockSearchResults()));
        expect(status).toBeEmptyDOMElement();

        await userEvent.click(screen.getByTestId(e2eSelectors.components.Tab.title('Browse')));
        expect(screen.getByRole('status')).toBe(status);
      });
    });
  });

  it('renders a loading state while waiting for search results', async () => {
    const rpd = createMockResourcePickerData();
    let promiseResolver: (value: unknown) => void = () => {};
    const promiseToResolve = new Promise((resolve) => {
      promiseResolver = resolve;
    });
    rpd.search = jest.fn().mockImplementation(() => promiseToResolve);

    render(<ResourcePicker {...defaultProps} resourcePickerData={rpd} />);

    const searchField = await screen.findByLabelText('Resource search');
    expect(searchField).toBeInTheDocument();

    await userEvent.type(searchField, 'sear');

    const loading = await screen.findByText('Loading...');
    expect(loading).toBeInTheDocument();

    // resolve the promise
    promiseResolver(mockSearchResults());

    const searchResult = await screen.findByLabelText('search-result');
    expect(searchResult).toBeInTheDocument();

    const loadingAfterResults = screen.queryByText('Loading...');
    expect(loadingAfterResults).not.toBeInTheDocument();
  });

  it('resets result when the user clears their search', async () => {
    render(<ResourcePicker {...defaultProps} resources={[noResourceURI]} />);
    const subscriptionCheckboxBeforeSearch = await screen.findByLabelText('Primary Subscription');
    expect(subscriptionCheckboxBeforeSearch).toBeInTheDocument();

    const searchRow1 = screen.queryByLabelText('search-result');
    expect(searchRow1).not.toBeInTheDocument();

    const searchField = await screen.findByLabelText('Resource search');
    expect(searchField).toBeInTheDocument();

    await userEvent.type(searchField, 'sea');

    const searchRow2 = await screen.findByLabelText('search-result');
    expect(searchRow2).toBeInTheDocument();

    const subscriptionCheckboxAfterSearch = screen.queryByLabelText('Primary Subscription');
    expect(subscriptionCheckboxAfterSearch).not.toBeInTheDocument();

    await userEvent.clear(searchField);

    const subscriptionCheckboxAfterClear = await screen.findByLabelText('Primary Subscription');
    expect(subscriptionCheckboxAfterClear).toBeInTheDocument();
  });

  it('should not throw an error if no namespaces are found - fallback used', async () => {
    const resourcePickerData = createMockResourcePickerData(['getResourceGroupsBySubscriptionId'], {
      azureResourceGraphDatasource: { getResourceGroups: jest.fn().mockResolvedValue([]) },
    });
    resourcePickerData.postResource = jest.fn().mockResolvedValueOnce({ data: [] });
    render(
      <ResourcePicker
        {...defaultProps}
        queryType={'metrics'}
        resourcePickerData={resourcePickerData}
        resources={[noResourceURI]}
      />
    );
    const subscriptionExpand = await screen.findByLabelText('Expand Primary Subscription');
    await userEvent.click(subscriptionExpand);
    const error = screen.queryByRole('alert');
    expect(error).toBeNull();
  });

  it('display a row for a selected resource even if it is not part of the current rows', async () => {
    const resourcePickerData = createMockResourcePickerData([]);
    resourcePickerData.fetchInitialRows = jest.fn().mockResolvedValue([]);
    render(
      <ResourcePicker
        {...defaultProps}
        resources={[
          {
            metricNamespace: 'Microsoft.Compute/virtualMachines',
            region: 'northeurope',
            resourceGroup: 'dev-3',
            resourceName: 'web-server',
            subscription: 'def-456',
          },
        ]}
        resourcePickerData={resourcePickerData}
      />
    );
    const checkbox = await screen.findAllByLabelText('web-server');
    expect(checkbox).toHaveLength(1);
    expect(checkbox.at(0)).toBeChecked();
  });

  describe('when the query editor re-renders while the picker is open', () => {
    const metricsProps = {
      ...defaultProps,
      queryType: 'metrics' as const,
      renderAdvanced: (
        resources: Array<string | AzureMonitorResource>,
        onChange: (resources: Array<string | AzureMonitorResource>) => void
      ) => <AdvancedResourcePicker resources={resources as AzureMonitorResource[]} onChange={onChange} />,
    };

    it('keeps the typed advanced values when the editor re-renders with no resources', async () => {
      const { rerender } = render(<ResourcePicker {...metricsProps} resources={[]} />);
      await userEvent.click(await screen.findByText('Advanced'));
      await userEvent.type(await screen.findByLabelText('Subscription'), 'def-123');
      expect(screen.getByLabelText('Subscription')).toHaveValue('def-123');

      rerender(<ResourcePicker {...metricsProps} resources={[]} />);

      expect(screen.getByLabelText('Subscription')).toHaveValue('def-123');
    });

    it('still runs a search typed just before the editor re-renders with no resources', async () => {
      const { rerender } = render(<ResourcePicker {...defaultProps} resources={[]} />);
      await userEvent.type(await screen.findByLabelText('Resource search'), 'sea');

      rerender(<ResourcePicker {...defaultProps} resources={[]} />);

      expect(await screen.findByLabelText('search-result')).toBeInTheDocument();
    });
  });

  describe('when rendering resource picker without any selectable entry types', () => {
    it('renders no checkboxes', async () => {
      render(<ResourcePicker {...defaultProps} selectableEntryTypes={[]} />);
      // wait for search to be visible to allow for async operations
      await screen.findByLabelText('Resource search');
      const checkboxes = screen.queryAllByRole('checkbox');
      expect(checkboxes.length).toBe(0);
    });
  });

  describe('filters', () => {
    beforeAll(() => {
      // Combobox uses a virtualized list; mock its dimensions so options render in jsdom.
      mockComboboxRect();
    });
    beforeEach(() => {
      config.featureToggles.azureResourcePickerUpdates = true;
    });
    it('should not render filters if feature toggle disabled', async () => {
      config.featureToggles.azureResourcePickerUpdates = false;
      render(<ResourcePicker {...defaultProps} queryType="metrics" />);

      // wait for search to be visible to allow for async operations
      await screen.findByLabelText('Resource search');

      expect(
        screen.queryByTestId(selectors.components.queryEditor.resourcePicker.filters.subscription.input)
      ).not.toBeInTheDocument();
      expect(
        screen.queryByTestId(selectors.components.queryEditor.resourcePicker.filters.type.input)
      ).not.toBeInTheDocument();
      expect(
        screen.queryByTestId(selectors.components.queryEditor.resourcePicker.filters.location.input)
      ).not.toBeInTheDocument();
    });

    it('should render subscription filter and load subscription options', async () => {
      render(<ResourcePicker {...defaultProps} />);

      await waitFor(() => {
        expect(defaultProps.datasource.getSubscriptions).toHaveBeenCalled();
      });

      const subscriptionFilter = await screen.findByTestId(
        selectors.components.queryEditor.resourcePicker.filters.subscription.input
      );
      expect(subscriptionFilter).toBeInTheDocument();
    });

    it('should render resource type filter for metrics query type', async () => {
      render(<ResourcePicker {...defaultProps} queryType="metrics" />);

      await waitFor(() => {
        expect(defaultProps.datasource.getMetricNamespaces).toHaveBeenCalled();
      });

      const resourceTypeFilter = await screen.findByTestId(
        selectors.components.queryEditor.resourcePicker.filters.type.input
      );
      expect(resourceTypeFilter).toBeInTheDocument();
    });

    it('should not render resource type filter for logs query type', async () => {
      render(<ResourcePicker {...defaultProps} />);

      // wait for search to be visible to allow for async operations
      await screen.findByLabelText('Resource search');

      const resourceTypeFilter = screen.queryByTestId(
        selectors.components.queryEditor.resourcePicker.filters.type.input
      );
      expect(resourceTypeFilter).not.toBeInTheDocument();
    });

    it('should render location filter and load location options', async () => {
      render(<ResourcePicker {...defaultProps} />);

      await waitFor(() => {
        expect(defaultProps.datasource.getLocations).toHaveBeenCalled();
      });

      const locationFilter = await screen.findByTestId(
        selectors.components.queryEditor.resourcePicker.filters.location.input
      );
      expect(locationFilter).toBeInTheDocument();
    });

    it('should call fetchInitialRows when subscription filter changes', async () => {
      const user = userEvent.setup();
      const mockFetchInitialRows = jest.spyOn(resourcePickerData, 'fetchInitialRows');

      render(<ResourcePicker {...defaultProps} />);

      const subscriptionFilter = await screen.findByTestId(
        selectors.components.queryEditor.resourcePicker.filters.subscription.input
      );
      await user.click(subscriptionFilter);
      await user.click(await screen.findByRole('option', { name: 'Primary Subscription' }));

      await waitFor(() => {
        expect(mockFetchInitialRows).toHaveBeenCalledWith(
          'logs',
          undefined,
          expect.objectContaining({
            subscriptions: ['def-123'],
            types: [],
            locations: [],
          })
        );
      });
    });

    it('should call fetchInitialRows when location filter changes', async () => {
      const user = userEvent.setup();
      const mockFetchInitialRows = jest.spyOn(resourcePickerData, 'fetchInitialRows');

      render(<ResourcePicker {...defaultProps} />);

      const locationFilter = await screen.findByTestId(
        selectors.components.queryEditor.resourcePicker.filters.location.input
      );
      await user.click(locationFilter);
      await user.click(await screen.findByRole('option', { name: 'North Europe' }));

      await waitFor(() => {
        expect(mockFetchInitialRows).toHaveBeenCalledWith(
          'logs',
          undefined,
          expect.objectContaining({
            subscriptions: [],
            types: [],
            locations: ['northeurope'],
          })
        );
      });
    });

    it('should call fetchInitialRows when resource type filter changes for metrics', async () => {
      const user = userEvent.setup();
      const mockFetchInitialRows = jest.spyOn(resourcePickerData, 'fetchInitialRows');

      (defaultProps.datasource.getMetricNamespaces as jest.Mock).mockResolvedValueOnce([
        { text: 'Kubernetes services', value: 'microsoft.containerservice/managedclusters' },
      ]);
      render(<ResourcePicker {...defaultProps} queryType="metrics" />);

      const typeFilter = await screen.findByTestId(selectors.components.queryEditor.resourcePicker.filters.type.input);
      await user.click(typeFilter);
      await user.click(await screen.findByRole('option', { name: 'Kubernetes services' }));
      await waitFor(() => {
        expect(mockFetchInitialRows).toHaveBeenCalledWith(
          'metrics',
          undefined,
          expect.objectContaining({
            subscriptions: [],
            types: ['microsoft.containerservice/managedclusters'],
            locations: [],
          })
        );
      });
    });
  });

  describe('recent resources', () => {
    beforeEach(() => {
      config.featureToggles.azureResourcePickerUpdates = true;
      window.localStorage.clear();
    });
    it('should not render tabbed view if feature toggle disabled', async () => {
      config.featureToggles.azureResourcePickerUpdates = false;
      render(<ResourcePicker {...defaultProps} />);

      // wait for search to be visible to allow for async operations
      await screen.findByLabelText('Resource search');

      expect(screen.queryByTestId(e2eSelectors.components.Tab.title('Browse'))).not.toBeInTheDocument();
      expect(screen.queryByTestId(e2eSelectors.components.Tab.title('Recent'))).not.toBeInTheDocument();
    });

    it('should render tabbed view', async () => {
      render(<ResourcePicker {...defaultProps} />);

      expect(await screen.findByTestId(e2eSelectors.components.Tab.title('Browse'))).toBeInTheDocument();
      expect(await screen.findByTestId(e2eSelectors.components.Tab.title('Recent'))).toBeInTheDocument();
    });

    it('should render tabbed view with no recent resources', async () => {
      render(<ResourcePicker {...defaultProps} />);

      const recent = await screen.findByTestId(e2eSelectors.components.Tab.title('Recent'));
      await userEvent.click(recent);

      expect(screen.getByText('No recent resources found')).toBeInTheDocument();
    });

    it('should render tabbed view with recent resources', async () => {
      const recentResources = [
        {
          id: 'aks-agentpool',
          name: 'aks-agentpool',
          type: 'Resource',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Compute/virtualMachineScaleSets/aks-agentpool',
          typeLabel: 'Virtual machine scale sets',
          location: 'eastus2',
        },
        {
          id: 'aks-systempool',
          name: 'aks-systempool',
          type: 'Resource',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Compute/virtualMachineScaleSets/aks-systempool',
          typeLabel: 'Virtual machine scale sets',
          location: 'eastus2',
        },
        {
          name: 'grafanadb',
          id: 'datasources-sqlserver/grafanadb',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Sql/servers/datasources-sqlserver/databases/grafanadb',
          resourceGroupName: 'main-rg',
          type: 'Resource',
          typeLabel: 'SQL databases',
          location: 'eastus2',
        },
      ];
      window.localStorage.setItem(RECENT_RESOURCES_KEY(defaultProps.queryType), JSON.stringify(recentResources));
      render(<ResourcePicker {...defaultProps} />);

      const recent = await screen.findByTestId(e2eSelectors.components.Tab.title('Recent'));
      await userEvent.click(recent);

      expect(screen.getByText(recentResources[0].name)).toBeInTheDocument();
      expect(screen.getByText(recentResources[1].name)).toBeInTheDocument();
      expect(screen.getByText(recentResources[2].name)).toBeInTheDocument();
    });

    it('should call onApply when recent resource is selected (metrics)', async () => {
      const recentResources = [
        {
          id: 'aks-agentpool',
          name: 'aks-agentpool',
          type: 'Resource',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Compute/virtualMachineScaleSets/aks-agentpool',
          typeLabel: 'Virtual machine scale sets',
          location: 'eastus2',
        },
        {
          id: 'aks-systempool',
          name: 'aks-systempool',
          type: 'Resource',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Compute/virtualMachineScaleSets/aks-systempool',
          typeLabel: 'Virtual machine scale sets',
          location: 'eastus2',
        },
        {
          name: 'grafanadb',
          id: 'datasources-sqlserver/grafanadb',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Sql/servers/datasources-sqlserver/databases/grafanadb',
          resourceGroupName: 'main-rg',
          type: 'Resource',
          typeLabel: 'SQL databases',
          location: 'eastus2',
        },
      ];
      const queryType = 'metrics';
      window.localStorage.setItem(RECENT_RESOURCES_KEY(queryType), JSON.stringify(recentResources));
      const onApply = jest.fn();
      render(<ResourcePicker {...defaultProps} queryType={queryType} onApply={onApply} />);

      const recent = await screen.findByTestId(e2eSelectors.components.Tab.title('Recent'));
      await userEvent.click(recent);

      const checkbox = await screen.findByLabelText(recentResources[0].name);
      await userEvent.click(checkbox);
      expect(checkbox).toBeChecked();
      const applyButton = screen.getByRole('button', { name: 'Apply' });
      await userEvent.click(applyButton);

      expect(onApply).toHaveBeenCalledTimes(1);
      expect(onApply).toHaveBeenCalledWith([
        {
          metricNamespace: 'Microsoft.Compute/virtualMachineScaleSets',
          region: 'eastus2',
          resourceGroup: 'main-rg',
          resourceName: 'aks-agentpool',
          subscription: 'def-123',
        },
      ]);
    });

    it('should call onApply when multiple recent resources are selected (metrics)', async () => {
      const recentResources = [
        {
          id: 'aks-agentpool',
          name: 'aks-agentpool',
          type: 'Resource',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Compute/virtualMachineScaleSets/aks-agentpool',
          typeLabel: 'Virtual machine scale sets',
          location: 'eastus2',
        },
        {
          id: 'aks-systempool',
          name: 'aks-systempool',
          type: 'Resource',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Compute/virtualMachineScaleSets/aks-systempool',
          typeLabel: 'Virtual machine scale sets',
          location: 'eastus2',
        },
        {
          name: 'grafanadb',
          id: 'datasources-sqlserver/grafanadb',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Sql/servers/datasources-sqlserver/databases/grafanadb',
          resourceGroupName: 'main-rg',
          type: 'Resource',
          typeLabel: 'SQL databases',
          location: 'eastus2',
        },
      ];
      const queryType = 'metrics';
      window.localStorage.setItem(RECENT_RESOURCES_KEY(queryType), JSON.stringify(recentResources));
      const onApply = jest.fn();
      render(<ResourcePicker {...defaultProps} queryType={queryType} onApply={onApply} />);

      const recent = await screen.findByTestId(e2eSelectors.components.Tab.title('Recent'));
      await userEvent.click(recent);

      const checkbox = await screen.findByLabelText(recentResources[0].name);
      await userEvent.click(checkbox);
      expect(checkbox).toBeChecked();
      const checkbox2 = await screen.findByLabelText(recentResources[1].name);
      await userEvent.click(checkbox2);
      expect(checkbox2).toBeChecked();
      const applyButton = screen.getByRole('button', { name: 'Apply' });
      await userEvent.click(applyButton);

      expect(onApply).toHaveBeenCalledTimes(1);
      expect(onApply).toHaveBeenCalledWith([
        {
          metricNamespace: 'Microsoft.Compute/virtualMachineScaleSets',
          region: 'eastus2',
          resourceGroup: 'main-rg',
          resourceName: 'aks-agentpool',
          subscription: 'def-123',
        },
        {
          metricNamespace: 'Microsoft.Compute/virtualMachineScaleSets',
          region: 'eastus2',
          resourceGroup: 'main-rg',
          resourceName: 'aks-systempool',
          subscription: 'def-123',
        },
      ]);
    });

    it('should not duplicate recent resources', async () => {
      const recentResources = [
        {
          id: 'aks-agentpool',
          name: 'aks-agentpool',
          type: 'Resource',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Compute/virtualMachineScaleSets/aks-agentpool',
          typeLabel: 'Virtual machine scale sets',
          location: 'eastus2',
        },
        {
          id: 'aks-systempool',
          name: 'aks-systempool',
          type: 'Resource',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Compute/virtualMachineScaleSets/aks-systempool',
          typeLabel: 'Virtual machine scale sets',
          location: 'eastus2',
        },
        {
          name: 'grafanadb',
          id: 'datasources-sqlserver/grafanadb',
          uri: '/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Sql/servers/datasources-sqlserver/databases/grafanadb',
          resourceGroupName: 'main-rg',
          type: 'Resource',
          typeLabel: 'SQL databases',
          location: 'eastus2',
        },
      ];
      const queryType = 'metrics';
      window.localStorage.setItem(RECENT_RESOURCES_KEY(queryType), JSON.stringify(recentResources));
      const onApply = jest.fn();
      render(<ResourcePicker {...defaultProps} queryType={queryType} onApply={onApply} />);

      const recent = await screen.findByTestId(e2eSelectors.components.Tab.title('Recent'));
      await userEvent.click(recent);

      const checkbox = await screen.findByLabelText(recentResources[0].name);
      await userEvent.click(checkbox);
      expect(checkbox).toBeChecked();
      const applyButton = screen.getByRole('button', { name: 'Apply' });
      await userEvent.click(applyButton);

      expect(onApply).toHaveBeenCalledTimes(1);
      expect(onApply).toHaveBeenCalledWith([
        {
          metricNamespace: 'Microsoft.Compute/virtualMachineScaleSets',
          region: 'eastus2',
          resourceGroup: 'main-rg',
          resourceName: 'aks-agentpool',
          subscription: 'def-123',
        },
      ]);
      expect(window.localStorage.getItem(RECENT_RESOURCES_KEY(queryType))).not.toBeNull();
      const recentResourcesFromStorage = JSON.parse(
        window.localStorage.getItem(RECENT_RESOURCES_KEY(queryType)) || '[]'
      );
      expect(recentResourcesFromStorage.length).toBe(3);
    });

    it('should not exceed 30 recent resources', async () => {
      const recentResources = [];
      for (let i = 0; i < 30; i++) {
        recentResources.push({
          id: `aks-agentpool-${i}`,
          name: `aks-agentpool-${i}`,
          type: 'Resource',
          uri: `/subscriptions/def-123/resourceGroups/main-rg/providers/Microsoft.Compute/virtualMachineScaleSets/aks-agentpool-${i}`,
          typeLabel: 'Virtual machine scale sets',
          location: 'eastus2',
        });
      }
      const queryType = 'metrics';
      window.localStorage.setItem(RECENT_RESOURCES_KEY(queryType), JSON.stringify(recentResources));
      expect(JSON.parse(window.localStorage.getItem(RECENT_RESOURCES_KEY(queryType)) || '[]')).toHaveLength(30);

      const onApply = jest.fn();
      render(<ResourcePicker {...defaultProps} queryType={queryType} onApply={onApply} />);

      const subscriptionButton = await screen.findByRole('button', { name: 'Expand Primary Subscription' });
      expect(subscriptionButton).toBeInTheDocument();
      expect(screen.queryByRole('button', { name: 'Expand A Great Resource Group' })).not.toBeInTheDocument();
      await userEvent.click(subscriptionButton);

      const resourceGroupButton = await screen.findByRole('button', { name: 'Expand A Great Resource Group' });
      await userEvent.click(resourceGroupButton);
      const checkbox = await screen.findByLabelText('web-server');
      await userEvent.click(checkbox);
      expect(checkbox).toBeChecked();
      const applyButton = screen.getByRole('button', { name: 'Apply' });
      await userEvent.click(applyButton);

      expect(onApply).toHaveBeenCalledTimes(1);
      expect(onApply).toHaveBeenCalledWith([
        {
          metricNamespace: 'Microsoft.Compute/virtualMachines',
          region: 'northeurope',
          resourceGroup: 'dev-3',
          resourceName: 'web-server',
          subscription: 'def-456',
        },
      ]);
      expect(window.localStorage.getItem(RECENT_RESOURCES_KEY(queryType))).not.toBeNull();
      const recentResourcesFromStorage: ResourceRowGroup = JSON.parse(
        window.localStorage.getItem(RECENT_RESOURCES_KEY(queryType)) || '[]'
      );
      expect(recentResourcesFromStorage.length).toBe(30);
      expect(recentResourcesFromStorage.find((resource) => resource.id === 'web-server')).toBeDefined();
      expect(recentResourcesFromStorage.find((resource) => resource.id === 'aks-agentpool-29')).not.toBeDefined();
    });
  });
});
