import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { Tenants } from '../index'

const listTenants = vi.fn()
const getTenantDetail = vi.fn()
const createTenantOwner = vi.fn()
const removeTenantOwner = vi.fn()
const upsertSettlementRule = vi.fn()
const getTenantSettlementRules = vi.fn()
const saveDefaultSettlementRule = vi.fn()
const publishExclusiveSettlementRule = vi.fn()
const disableExclusiveSettlementRule = vi.fn()
const bindTenantDomain = vi.fn()
const getPlatformTenantBrand = vi.fn()
const updatePlatformTenantBrand = vi.fn()
const getAdminRevenueReport = vi.fn()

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
  upsertSettlementRule: (...args: unknown[]) => upsertSettlementRule(...args),
  getTenantSettlementRules: (...args: unknown[]) =>
    getTenantSettlementRules(...args),
  getSettlementRuleOptions: vi.fn(),
  saveDefaultSettlementRule: (...args: unknown[]) =>
    saveDefaultSettlementRule(...args),
  publishExclusiveSettlementRule: (...args: unknown[]) =>
    publishExclusiveSettlementRule(...args),
  disableExclusiveSettlementRule: (...args: unknown[]) =>
    disableExclusiveSettlementRule(...args),
  createTenantOwner: (...args: unknown[]) => createTenantOwner(...args),
  removeTenantOwner: (...args: unknown[]) => removeTenantOwner(...args),
  getPlatformTenantBrand: (...args: unknown[]) =>
    getPlatformTenantBrand(...args),
  updatePlatformTenantBrand: (...args: unknown[]) =>
    updatePlatformTenantBrand(...args),
  getAdminRevenueReport: (...args: unknown[]) =>
    getAdminRevenueReport(...args),
  downloadAdminRevenueReport: vi.fn(),
}))

const emptyRevenueReport = {
  scope: { is_root: true, tenant_id: 0, tenant_type: 'platform' },
  filters: { view: 'events', page: 1, page_size: 20 },
  summary: {
    event_count: 0,
    total_amount_quota: 0,
    total_consumption_micro_minor: '0',
    total_commissionable_amount_quota: 0,
    total_commissionable_micro_minor: '0',
    share_count: 0,
    total_share_payable_micro_minor: '0',
    provider_entry_count: 0,
    debt_recovery_micro_minor: '0',
    compensation_cost_micro_minor: '0',
    total_provider_entry_micro_minor: '0',
  },
  items: [],
  total: 0,
  page: 1,
  page_size: 20,
}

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
  getPlatformTenantBrand.mockResolvedValue({
    values: {},
    overrides: {},
  })
  getAdminRevenueReport.mockResolvedValue(emptyRevenueReport)
  getTenantSettlementRules.mockResolvedValue({
    tenant_id: 2,
    default_rule: null,
    exclusive_rules: [],
    options: { providers: [], models: [], beneficiaries: [] },
  })
  updatePlatformTenantBrand.mockResolvedValue({
    values: {},
    overrides: {},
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
        /Enable requires at least one activated owner/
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

  it('shows the path address for a tenant and hides domain management', async () => {
    const user = userEvent.setup()
    renderTenants()
    await user.click(await screen.findByText('Acme'))

    expect(await screen.findByText('Tenant address')).toBeVisible()
    expect(await screen.findByText(/\/acme$/)).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Bind domain' })).toBeNull()
    expect(screen.queryByText('Domains')).toBeNull()
  })

  it('adds a beneficiary from the dropdown and saves the default settlement rule', async () => {
    const user = userEvent.setup()
    const platformBeneficiary = {
      id: 11,
      type: 'platform',
      code: 'platform',
      tenant_id: null,
      investor_ref: '',
      status: 'active',
      created_at: 0,
    }
    const centerBeneficiary = {
      id: 12,
      type: 'compute_center',
      code: 'center01',
      tenant_id: 3,
      investor_ref: '',
      status: 'active',
      created_at: 0,
    }
    getTenantSettlementRules
      .mockResolvedValueOnce({
        tenant_id: 2,
        default_rule: null,
        exclusive_rules: [],
        options: {
          providers: [],
          models: [],
          beneficiaries: [platformBeneficiary, centerBeneficiary],
        },
      })
      .mockResolvedValue({
        tenant_id: 2,
        default_rule: {
          scope: {
            id: 10,
            tenant_id: 2,
            model_name: null,
            provider_tenant_id: 2,
            rule_type: 'default',
            specificity: 0,
            status: 'active',
            scope_key: 'tenant:2:provider:2:default',
            created_at: 0,
          },
          current_rule: {
            rule: {
              id: 101,
              scope_id: 10,
              valid_from: 1700000000,
              valid_to: null,
              version: 1,
              status: 'active',
              created_at: 0,
            },
            items: [
              {
                id: 1,
                rule_id: 101,
                beneficiary_id: 11,
                ratio_bps: 10000,
                sort_order: 0,
                created_at: 0,
              },
            ],
            beneficiaries: [],
          },
          history: [],
        },
        exclusive_rules: [],
        options: {
          providers: [],
          models: [],
          beneficiaries: [platformBeneficiary, centerBeneficiary],
        },
      })
    saveDefaultSettlementRule.mockResolvedValue({})
    renderTenants()
    await user.click(await screen.findByText('Acme'))
    await screen.findByText('Settlement Rules')
    await user.click(screen.getByRole('button', { name: 'Add beneficiary' }))
    await user.click(screen.getByRole('combobox', { name: 'Beneficiary' }))
    await user.click(
      await screen.findByRole('option', { name: /Platform · platform/ })
    )
    const ratioInput = screen.getByLabelText('Ratio (bps)')
    await user.clear(ratioInput)
    await user.type(ratioInput, '10000')
    await user.click(
      screen.getByRole('button', { name: 'Save default rule' })
    )
    await waitFor(() =>
      expect(saveDefaultSettlementRule).toHaveBeenCalledWith(2, {
        items: [{ beneficiary_id: 11, ratio_bps: 10000 }],
      })
    )
    await waitFor(() =>
      expect(getTenantSettlementRules).toHaveBeenCalledTimes(2)
    )
  })

  it('removes a saved beneficiary and saves the remaining ratios', async () => {
    const user = userEvent.setup()
    getTenantSettlementRules.mockResolvedValue({
      tenant_id: 2,
      default_rule: {
        scope: {
          id: 10,
          tenant_id: 2,
          model_name: null,
          provider_tenant_id: 2,
          rule_type: 'default',
          specificity: 0,
          status: 'active',
          scope_key: 'tenant:2:provider:2:default',
          created_at: 0,
        },
        current_rule: {
          rule: {
            id: 101,
            scope_id: 10,
            valid_from: 1700000000,
            valid_to: null,
            version: 2,
            status: 'active',
            created_at: 0,
          },
          items: [
            {
              id: 1,
              rule_id: 101,
              beneficiary_id: 11,
              ratio_bps: 5000,
              sort_order: 0,
              created_at: 0,
            },
            {
              id: 2,
              rule_id: 101,
              beneficiary_id: 12,
              ratio_bps: 5000,
              sort_order: 1,
              created_at: 0,
            },
          ],
          beneficiaries: [],
        },
        history: [],
      },
      exclusive_rules: [],
      options: {
        providers: [],
        models: [],
        beneficiaries: [
          {
            id: 11,
            type: 'platform',
            code: 'platform',
            tenant_id: null,
            investor_ref: '',
            status: 'active',
            created_at: 0,
          },
          {
            id: 12,
            type: 'distributor',
            code: 'supply01',
            tenant_id: 3,
            investor_ref: '',
            status: 'active',
            created_at: 0,
          },
        ],
      },
    })
    saveDefaultSettlementRule.mockResolvedValue({})
    renderTenants()
    await user.click(await screen.findByText('Acme'))
    const supplyText = await screen.findByText(/supply01/)
    const row = supplyText.closest('.flex-wrap')
    expect(row).not.toBeNull()
    if (!row) return
    await user.click(within(row as HTMLElement).getByRole('button', { name: 'Remove' }))
    expect(screen.queryByText(/supply01/)).toBeNull()
    const ratioInput = screen.getByLabelText('Ratio (bps)')
    await user.clear(ratioInput)
    await user.type(ratioInput, '10000')
    await user.click(
      screen.getByRole('button', { name: 'Save default rule' })
    )
    await waitFor(() =>
      expect(saveDefaultSettlementRule).toHaveBeenCalledWith(2, {
        items: [{ beneficiary_id: 11, ratio_bps: 10000 }],
      })
    )
    await waitFor(() =>
      expect(getTenantSettlementRules).toHaveBeenCalledTimes(2)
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
    expect(await screen.findByText('Owner account created')).toBeVisible()
    expect(screen.getAllByText(/\/acme\/sign-in/).length).toBeGreaterThan(0)
  })

  it('removes an email-less owner only after confirming the account will be disabled', async () => {
    const user = userEvent.setup()
    removeTenantOwner.mockResolvedValue(undefined)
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
      members: [
        {
          id: 1,
          tenant_id: 2,
          user_id: 7,
          role: 'owner',
          username: 'owner1',
          email: '',
          status: 1,
        },
      ],
    })
    renderTenants()
    await user.click(await screen.findByText('Acme'))

    expect(await screen.findByText(/\/acme\/sign-in/)).toBeVisible()
    expect(screen.queryByPlaceholderText('Owner email')).toBeNull()
    expect(screen.queryByRole('button', { name: 'Assign Owner' })).toBeNull()

    const ownersCard = screen
      .getByText('Owners')
      .closest('[data-slot="card"]') as HTMLElement
    await user.click(
      within(ownersCard).getByRole('button', { name: 'Remove' })
    )
    expect(
      await screen.findByText(/This owner has no email/)
    ).toBeVisible()
    const confirmButtons = screen.getAllByRole('button', { name: 'Remove' })
    await user.click(confirmButtons.at(-1) as HTMLElement)
    await waitFor(() => expect(removeTenantOwner).toHaveBeenCalledWith(2, 7))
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

  it('edits and saves every platform brand field and refreshes status', async () => {
    const user = userEvent.setup()
    const platformTenant = {
      id: 1,
      code: 'platform',
      type: 'platform',
      name: 'Platform HQ',
      platform_name: 'Old Platform',
      logo_url: 'https://old.example/logo.png',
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
    getPlatformTenantBrand.mockResolvedValue({
      values: {
        'brand.platform_name': 'Old Platform',
        'brand.logo_url': 'https://old.example/logo.png',
        'brand.docs_link': 'https://old.example/docs',
        'brand.footer_html': '<p>Old footer</p>',
        'brand.about': '<p>Old about</p>',
        'brand.home_page_content': '<p>Old home</p>',
        'brand.user_agreement': '<p>Old terms</p>',
        'brand.privacy_policy': '<p>Old privacy</p>',
      },
      overrides: {},
    })
    updatePlatformTenantBrand.mockResolvedValue({
      values: {
        'brand.platform_name': 'New Platform',
        'brand.logo_url': '',
        'brand.docs_link': '',
        'brand.footer_html': '',
        'brand.about': '',
        'brand.home_page_content': '',
        'brand.user_agreement': '',
        'brand.privacy_policy': '',
      },
      overrides: {},
    })
    client.setQueryData(STATUS_QUERY_KEY, {
      system_name: 'Old Platform',
      logo: 'https://old.example/logo.png',
    })
    const statusGet = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: { system_name: 'New Platform', logo: '' },
      },
    } as never)

    renderTenants()
    await user.click(await screen.findByText('Platform HQ'))
    const nameInput = await screen.findByLabelText('Platform Name')
    expect(getPlatformTenantBrand).toHaveBeenCalledWith(1)
    expect(nameInput).toHaveValue('Old Platform')
    expect(screen.getByLabelText('Logo URL')).toHaveValue(
      'https://old.example/logo.png'
    )
    expect(screen.getByLabelText('Docs Link')).toHaveValue(
      'https://old.example/docs'
    )
    expect(screen.getByLabelText('Footer HTML')).toHaveValue(
      '<p>Old footer</p>'
    )
    expect(screen.getByLabelText('About')).toHaveValue('<p>Old about</p>')
    expect(screen.getByLabelText('Home Page Content')).toHaveValue(
      '<p>Old home</p>'
    )
    expect(screen.getByLabelText('User Agreement')).toHaveValue(
      '<p>Old terms</p>'
    )
    expect(screen.getByLabelText('Privacy Policy')).toHaveValue(
      '<p>Old privacy</p>'
    )

    const card = screen
      .getByText('Platform Brand')
      .closest('[data-slot="card"]') as HTMLElement
    const brand = within(card)
    const saveButton = brand.getByRole('button', { name: 'Save' })

    await user.clear(nameInput)
    await user.click(saveButton)
    expect(
      await screen.findByText('Platform name is required')
    ).toBeVisible()
    expect(updatePlatformTenantBrand).not.toHaveBeenCalled()

    await user.type(nameInput, 'New Platform')
    for (const label of [
      'Logo URL',
      'Docs Link',
      'Footer HTML',
      'About',
      'Home Page Content',
      'User Agreement',
      'Privacy Policy',
    ]) {
      await user.clear(screen.getByLabelText(label))
    }
    await user.click(saveButton)

    await waitFor(() =>
      expect(updatePlatformTenantBrand).toHaveBeenCalledWith(1, {
        'brand.platform_name': 'New Platform',
        'brand.logo_url': '',
        'brand.docs_link': '',
        'brand.footer_html': '',
        'brand.about': '',
        'brand.home_page_content': '',
        'brand.user_agreement': '',
        'brand.privacy_policy': '',
      })
    )
    await waitFor(() => expect(statusGet).toHaveBeenCalled())
    await waitFor(() =>
      expect(
        (client.getQueryData(STATUS_QUERY_KEY) as Record<string, unknown>)
          ?.system_name
      ).toBe('New Platform')
    )
  })
})
