import type { ReactElement } from 'react';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, type RenderOptions } from '@testing-library/react';
import { ConfirmProvider, TooltipProvider } from '@/design-system';
import { I18nProvider } from '@/i18n';

export interface ProviderRenderOptions extends Omit<RenderOptions, 'wrapper'> {
  initialEntries?: string[];
  routePath?: string;
}

export function renderWithProviders(
  ui: ReactElement,
  { initialEntries = ['/'], routePath, ...options }: ProviderRenderOptions = {},
) {
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 }, mutations: { retry: false } } });
  const routes = routePath
    ? [{ path: routePath, element: ui }, { path: '*', element: <div data-testid="test-fallback-route" /> }]
    : [{ path: '*', element: ui }];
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
