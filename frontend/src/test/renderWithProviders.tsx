import type { ReactElement } from 'react';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, type RenderOptions } from '@testing-library/react';
import { ConfirmProvider, TooltipProvider } from '@/design-system';
import { I18nProvider } from '@/i18n';
import { GlobalAiProvider } from '@/modules/ai/GlobalAiContext';

export interface ProviderRenderOptions extends Omit<RenderOptions, 'wrapper'> {
  initialEntries?: string[];
  routePath?: string;
}

export function renderWithProviders(
  ui: ReactElement,
  { initialEntries = ['/'], routePath, ...options }: ProviderRenderOptions = {},
) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } } });
  const wrapped = <GlobalAiProvider>{ui}</GlobalAiProvider>;
  const routes = routePath
    ? [{ path: routePath, element: wrapped }, { path: '*', element: <div data-testid="test-fallback-route" /> }]
    : [{ path: '*', element: wrapped }];
  const router = createMemoryRouter(routes, { initialEntries });
  return {
    queryClient,
    router,
    ...render(
      <QueryClientProvider client={queryClient}>
        <I18nProvider><TooltipProvider><ConfirmProvider><RouterProvider router={router} /></ConfirmProvider></TooltipProvider></I18nProvider>
      </QueryClientProvider>,
      options,
    ),
  };
}
