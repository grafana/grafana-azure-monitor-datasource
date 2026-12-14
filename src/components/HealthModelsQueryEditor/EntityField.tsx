import { t } from '@grafana/i18n';
import { Combobox, type ComboboxOption } from '@grafana/ui';

import { Field } from '../shared/Field';

interface EntityFieldProps {
  entities: Array<ComboboxOption<string>>;
  selectedEntityName?: string;
  loading: boolean;
  onChange: (selection: ComboboxOption<string>) => void;
}

const EntityField = ({ entities, selectedEntityName, loading, onChange }: EntityFieldProps) => (
  <Field
    label={t('components.health-models-query-editor.label-entity', 'Entity')}
    tooltip={t(
      'components.health-models-query-editor.tooltip-entity',
      'Includes this entity and all of its descendants. The root parent is selected automatically.'
    )}
    labelWidth={12}
  >
    <Combobox
      aria-label={t('components.health-models-query-editor.aria-label-entity', 'Azure Monitor Health Models entity')}
      options={entities}
      noOptionsMessage={t('components.health-models-query-editor.no-entities-found', 'No entities found')}
      value={selectedEntityName}
      onChange={onChange}
      loading={loading}
      width={30}
    />
  </Field>
);

export default EntityField;
