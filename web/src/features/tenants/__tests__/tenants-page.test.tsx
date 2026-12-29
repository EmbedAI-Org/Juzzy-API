import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { Tenants } from '../index'

const listTenants = vi.fn()
const getTenantDetail = vi.fn()

vi.mock('../api', () => ({
  listTenants: (...args: unknown[]) => listTenants(...args),
  getTenantDetail: (...args: unknown[]) => getTenantDetail(...args),
  createTenant: vi.fn(),
  updateTenant: vi.fn(),
  enableTenant: vi.fn(),
  disableTenant: vi.fn(),
  softDeleteTenant: vi.fn(),
  bindTenantDomain: vi.fn(),
  beginDomainVerification: vi.fn(),
  confirmDomainVerification: vi.fn(),
  releaseTenantDomain: vi.fn(),
  transferTenantDomain: vi.fn(),
  createOwnerInvitation: vi.fn(),
  revokeOwnerInvitation: vi.fn(),
  reissueOwnerInvitation: vi.fn(),
  upsertSettlementRule: vi.fn(),
  assignTenantOwner: vi.fn(),
  removeTenantOwner: vi.fn(),
}))

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  listTenants.mockResolvedValue([
    {
      id: 2,
      code: 'acme',
      type: 'distributor',
      name: 'Acme',
      platform_name: 'Acme',
      logo_url: '',
      status: 0,
      active_domain_id: null,
      active_api_domain_id: null,
      brand_config: '',
      created_at: 0,
      updated_at: 0,
    },
  ])
  getTenantDetail.mockResolvedValue({
    tenant: {
      id: 2,
      code: 'acme',
      type: 'distributor',
      name: 'Acme',
      platform_name: 'Acme',
      logo_url: '',
      status: 0,
      active_domain_id: null,
      active_api_domain_id: null,
      brand_config: '',
      created_at: 0,
      updated_at: 0,
    },
    domains: [],
    members: [],
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.clearAllMocks()
})

function renderTenants() {
  return render(
    <QueryClientProvider client={client}>
      <Tenants />
    </QueryClientProvider>
  )
}

describe('Tenants admin page', () => {
  it('shows the enable gate hint for a disabled tenant', async () => {
    const user = userEvent.setup()
    renderTenants()
    await user.click(await screen.findByText('Acme'))
    expect(
      await screen.findByText(
        /Enable requires verified site and API domains/
      )
    ).toBeVisible()
  })

  it('validates the create form before calling the API', async () => {
    const user = userEvent.setup()
    renderTenants()
    await screen.findByText('Acme')
    await user.click(screen.getByRole('button', { name: 'Create Tenant' }))
    const createButtons = screen.getAllByRole('button', { name: 'Create' })
    const lastCreateButton = createButtons.at(-1)
    expect(lastCreateButton).toBeDefined()
    if (!lastCreateButton) return
    await user.click(lastCreateButton)
    expect(
      await screen.findByText('Code must be 3-63 lowercase letters, digits or hyphens')
    ).toBeVisible()
  })
})
