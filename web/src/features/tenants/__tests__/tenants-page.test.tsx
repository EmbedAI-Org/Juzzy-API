import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { Tenants } from '../index'

const listTenants = vi.fn()
const getTenantDetail = vi.fn()
const createTenantOwner = vi.fn()
const upsertSettlementRule = vi.fn()
const bindTenantDomain = vi.fn()

vi.mock('../api', () => ({
  listTenants: (...args: unknown[]) => listTenants(...args),
  getTenantDetail: (...args: unknown[]) => getTenantDetail(...args),
  createTenant: vi.fn(),
  updateTenant: vi.fn(),
  enableTenant: vi.fn(),
  disableTenant: vi.fn(),
  softDeleteTenant: vi.fn(),
  bindTenantDomain: (...args: unknown[]) => bindTenantDomain(...args),
  beginDomainVerification: vi.fn(),
  confirmDomainVerification: vi.fn(),
  releaseTenantDomain: vi.fn(),
  transferTenantDomain: vi.fn(),
  createOwnerInvitation: vi.fn(),
  revokeOwnerInvitation: vi.fn(),
  reissueOwnerInvitation: vi.fn(),
  upsertSettlementRule: (...args: unknown[]) => upsertSettlementRule(...args),
  createTenantOwner: (...args: unknown[]) => createTenantOwner(...args),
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

  it('asks for confirmation before binding a platform domain', async () => {
    const user = userEvent.setup()
    const platformTenant = {
      id: 1,
      code: 'platform',
      type: 'platform',
      name: 'Platform',
      platform_name: 'Platform',
      logo_url: '',
      status: 1,
      active_domain_id: null,
      active_api_domain_id: null,
      brand_config: '',
      created_at: 0,
      updated_at: 0,
    }
    listTenants.mockResolvedValue([platformTenant])
    getTenantDetail.mockResolvedValue({
      tenant: platformTenant,
      domains: [],
      members: [],
    })
    bindTenantDomain.mockResolvedValue({})

    renderTenants()
    await user.click(await screen.findByText('Platform'))
    await user.type(await screen.findByPlaceholderText('Host'), 'platform.example.test')
    await user.click(screen.getByRole('button', { name: 'Bind domain' }))

    expect(bindTenantDomain).not.toHaveBeenCalled()
    expect(
      await screen.findByText(/current address will stop working/i)
    ).toBeVisible()

    await user.click(screen.getByRole('button', { name: 'Confirm and bind' }))
    await waitFor(() =>
      expect(bindTenantDomain).toHaveBeenCalledWith(1, {
        purpose: 'site',
        host: 'platform.example.test',
        public_origin: undefined,
      })
    )
  })

  it('saves a first default settlement rule for a tenant without beneficiaries', async () => {
    const user = userEvent.setup()
    upsertSettlementRule.mockResolvedValue({})
    renderTenants()
    await user.click(await screen.findByText('Acme'))
    const codeInput = await screen.findByLabelText('Beneficiary code')
    await user.type(codeInput, 'platform')
    const ratioInput = screen.getByLabelText('Ratio (bps)')
    await user.clear(ratioInput)
    await user.type(ratioInput, '10000')
    await user.click(
      screen.getByRole('button', { name: 'Save settlement rule' })
    )
    await waitFor(() =>
      expect(upsertSettlementRule).toHaveBeenCalledWith(2, {
        items: [{ type: 'platform', code: 'platform', ratio_bps: 10000 }],
      })
    )
  })

  it('creates an owner account with username and password', async () => {
    const user = userEvent.setup()
    createTenantOwner.mockResolvedValue({})
    renderTenants()
    await user.click(await screen.findByText('Acme'))
    await user.type(
      await screen.findByPlaceholderText('Owner username'),
      'owner1'
    )
    await user.type(
      screen.getByPlaceholderText('Owner password'),
      'Str0ngPass!2026'
    )
    await user.click(screen.getByRole('button', { name: 'Create owner' }))
    await waitFor(() =>
      expect(createTenantOwner).toHaveBeenCalledWith(2, {
        username: 'owner1',
        password: 'Str0ngPass!2026',
      })
    )
  })

  it('rejects an owner username containing @ before calling the API', async () => {
    const user = userEvent.setup()
    renderTenants()
    await user.click(await screen.findByText('Acme'))
    await user.type(
      await screen.findByPlaceholderText('Owner username'),
      'bad@name'
    )
    await user.type(
      screen.getByPlaceholderText('Owner password'),
      'Str0ngPass!2026'
    )
    await user.click(screen.getByRole('button', { name: 'Create owner' }))
    expect(await screen.findByText('Username must not contain @')).toBeVisible()
    expect(createTenantOwner).not.toHaveBeenCalled()
  })
})
