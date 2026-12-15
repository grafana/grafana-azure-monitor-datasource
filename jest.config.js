process.env.TZ = 'Pacific/Easter';

const baseConfig = require('./.config/jest.config');

module.exports = {
  ...baseConfig,
  // d3-color and d3-interpolate now ship .mjs files. The scaffolded transform only matches
  // .js/.ts, so Jest loads them as CommonJS and fails on `export`. Remove this once .config
  // is on a create-plugin version that includes grafana/plugin-tools#3051.
  transform: {
    ...baseConfig.transform,
    '^.+\\.mjs$': baseConfig.transform['^.+\\.(t|j)sx?$'],
  },
  moduleNameMapper: {
    ...baseConfig.moduleNameMapper,
    // Override the scaffolded `.config` mock so SVG props (aria-label, event
    // handlers) are forwarded to the DOM node. See the mock for details.
    'react-inlinesvg': '<rootDir>/src/__mocks__/react-inlinesvg.tsx',
    '^monaco-editor$': '<rootDir>/src/__mocks__/monaco-editor.ts',
    '^@grafana/test-utils$': '<rootDir>/src/__mocks__/@grafana/test-utils.ts',
    '^@kusto/monaco-kusto$': '<rootDir>/src/__mocks__/@kusto/monaco-kusto.ts',
  },
  transformIgnorePatterns: [
    require('./.config/jest/utils').nodeModulesToTransform([
      ...require('./.config/jest/utils').grafanaESModules,
      '@react-hookz/web',
      '@ver0/deep-equal',
      '@grafana/plugin-ui',
      '@marcbachmann/cel-js',
      'monaco-editor',
      '@openfeature/ofrep-web-provider',
      '@openfeature/web-sdk',
      '@openfeature/react-sdk',
      '@lezer/lr',
      '@lezer/common',
      '@lezer/highlight',
      '@grafana/lezer-logql',
    ]),
  ],
};
