import { t } from '@grafana/i18n';
import { Combobox, type ComboboxOption } from '@grafana/ui';

import { AzureHealthModelsResultFormat } from '../../dataquery';
import { Field } from '../shared/Field';

interface HealthModelsFormatFieldProps {
  selectedFormat: AzureHealthModelsResultFormat;
  disabled: boolean;
  onFormatChange: (selection: ComboboxOption<AzureHealthModelsResultFormat>) => void;
}

const HealthModelsFormatField = ({ selectedFormat, disabled, onFormatChange }: HealthModelsFormatFieldProps) => {
  const options: Array<ComboboxOption<AzureHealthModelsResultFormat>> = [
    {
      label: t('components.health-models-query-editor.format-model-snapshot', 'Health Model Snapshot'),
      value: AzureHealthModelsResultFormat.ModelGraph,
    },
    {
      label: t('components.health-models-query-editor.format-entity-history', 'Health Model Entity History'),
      value: AzureHealthModelsResultFormat.TimeSeries,
    },
  ];

  return (
    <Field label={t('components.health-models-query-editor.label-format', 'Format')} labelWidth={12}>
      <Combobox
        aria-label={t('components.health-models-query-editor.aria-label-format', 'Azure Monitor Health Models format')}
        options={options}
        value={selectedFormat}
        onChange={onFormatChange}
        disabled={disabled}
        width={30}
      />
    </Field>
  );
};

export default HealthModelsFormatField;
