import js from '@eslint/js';
import globals from 'globals';
import reactHooks from 'eslint-plugin-react-hooks';
import reactRefresh from 'eslint-plugin-react-refresh';
import tseslint from 'typescript-eslint';
import { defineConfig, globalIgnores } from 'eslint/config';

export default defineConfig([
  globalIgnores(['dist']),
  {
    files: ['**/*.{ts,tsx}'],
    extends: [
      js.configs.recommended,
      tseslint.configs.recommendedTypeChecked,
      reactHooks.configs.flat.recommended,
      reactRefresh.configs.vite,
    ],
    languageOptions: {
      globals: globals.browser,
      parserOptions: {
        projectService: true,
        tsconfigRootDir: import.meta.dirname,
      },
    },
    rules: {
      'react-hooks/set-state-in-effect': 'off',
    },
  },
  {
    // Design-token discipline: keep raw colors strictly inside design-system tokens,
    // appearance pre-paint script, and isolated HTML preview builders.
    files: ['src/**/*.{ts,tsx}'],
    ignores: [
      'src/design-system/styles/**',
      'src/lib/appearancePrePaint.ts',
      'src/design-system/CodeEditor.tsx',
      'src/design-system/CodeEditorInner.tsx',
    ],
    rules: {
      'no-restricted-syntax': [
        'error',
        {
          selector: 'Literal[value=/#[0-9a-fA-F]{3,8}/]',
          message: 'Raw hex color: use a semantic token class from design-system/styles/tokens.css.',
        },
        {
          selector: 'Literal[value=/rgba?[(]/]',
          message: 'Raw rgb()/rgba() color: use a semantic token from design-system/styles/tokens.css.',
        },
      ],
    },
  },
]);
