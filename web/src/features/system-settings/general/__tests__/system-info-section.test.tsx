import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { SystemInfoSection } from '../system-info-section'

function renderSection() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => (
        <SystemInfoSection
          defaultValues={{ ServerAddress: '', TaskPublicAddress: '' }}
        />
      ),
    }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

describe('SystemInfoSection', () => {
  it('keeps server addresses and points branding to tenant management', async () => {
    renderSection()
    expect(await screen.findByText('System Information')).toBeVisible()
    expect(screen.getByLabelText('Server Address')).toBeVisible()
    expect(screen.getByLabelText('Async Task Public Address')).toBeVisible()
    expect(
      screen.getByRole('link', { name: 'Go to Tenant Management' })
    ).toHaveAttribute('href', '/tenants')
    for (const label of [
      'System Name',
      'Logo URL',
      'Documentation Link',
      'Footer',
      'About',
      'Home Page Content',
      'User Agreement',
      'Privacy Policy',
    ]) {
      expect(screen.queryByLabelText(label)).toBeNull()
    }
  })
})
