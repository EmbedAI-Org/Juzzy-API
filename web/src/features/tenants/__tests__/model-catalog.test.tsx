import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { tenantModelStatusLabel } from '../labels'
import { TenantModelCatalog } from '../model-catalog'
import type { TenantModelRow } from '../types'

const getTenantModels = vi.fn()
const updateTenantModel = vi.fn()
const getAdminTenantModels = vi.fn()
const updateAdminTenantModel = vi.fn()
const upsertAdminTenantModelSource = vi.fn()
const deleteAdminTenantModelSource = vi.fn()

vi.mock('../api', () => ({
  getTenantModels: (...args: unknown[]) => getTenantModels(...args),
  updateTenantModel: (...args: unknown[]) => updateTenantModel(...args),
  getAdminTenantModels: (...args: unknown[]) => getAdminTenantModels(...args),
  updateAdminTenantModel: (...args: unknown[]) =>
    updateAdminTenantModel(...args),
  upsertAdminTenantModelSource: (...args: unknown[]) =>
    upsertAdminTenantModelSource(...args),
  deleteAdminTenantModelSource: (...args: unknown[]) =>
    deleteAdminTenantModelSource(...args),
}))

function makeRow(overrides: Partial<TenantModelRow> = {}): TenantModelRow {
  return {
    model_name: 'gpt-4o',
    model: 'gpt-4o',
    global_status: 1,
    status: 'listed',
    root_locked: false,
    status_reason: '',
    sort_order: 0,
    display_text: '',
    source_policy: '',
    version: 3,
    sources: [
      {
        id: 1,
        tenant_id: 7,
        model_name: 'gpt-4o',
        provider_tenant_id: 12,
        status: 'active',
        platform_auto_dispatch: false,
      },
    ],
    access: {
      allowed: true,
      displayable: true,
      reason: '',
      status: 'listed',
      root_locked: false,
      status_version: 3,
      pricing_version: 0,
    },
    ...overrides,
  }
}

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.clearAllMocks()
})

function renderCatalog(ui: React.ReactNode) {
  return render(<QueryClientProvider client={client}>{ui}</QueryClientProvider>)
}

describe('TenantModelCatalog', () => {
  it('maps model status labels', () => {
    const t = (key: string) => `translated:${key}`
    expect(tenantModelStatusLabel(t, 'listed')).toBe('translated:Listed')
    expect(tenantModelStatusLabel(t, 'hidden')).toBe('translated:Hidden')
    expect(tenantModelStatusLabel(t, 'delisted')).toBe('translated:Delisted')
    expect(tenantModelStatusLabel(t, 'custom')).toBe('custom')
  })

  it('renders visibility and callability badges for listed and hidden models', async () => {
    getTenantModels.mockResolvedValue([
      makeRow(),
      makeRow({
        model_name: 'hidden-model',
        model: 'hidden-model',
        status: 'hidden',
        access: {
          allowed: true,
          displayable: false,
          reason: '',
          status: 'hidden',
          root_locked: false,
          status_version: 3,
          pricing_version: 0,
        },
      }),
      makeRow({
        model_name: 'off-model',
        model: 'off-model',
        status: 'delisted',
        access: {
          allowed: false,
          displayable: false,
          reason: 'model_not_available',
          status: 'delisted',
          root_locked: false,
          status_version: 3,
          pricing_version: 0,
        },
      }),
    ])

    renderCatalog(<TenantModelCatalog />)
    await screen.findByText('gpt-4o')
    expect(screen.getByText('Customer visible')).toBeTruthy()
    expect(screen.getAllByText('Callable').length).toBe(2)
    expect(screen.getAllByText('Not customer visible').length).toBe(2)
    expect(screen.getByText('Not callable')).toBeTruthy()
    expect(screen.getByText(/model_not_available/)).toBeTruthy()
  })

  it('keeps root-locked models read-only for owners', async () => {
    getTenantModels.mockResolvedValue([
      makeRow({ root_locked: true, status_reason: 'locked by platform' }),
    ])
    renderCatalog(<TenantModelCatalog />)
    await screen.findByText('gpt-4o')
    expect(screen.getByText('Locked by root')).toBeTruthy()
    expect(
      screen.getByText(
        'This model is locked by root and cannot be changed here.'
      )
    ).toBeTruthy()
    const saveButtons = screen.getAllByRole('button', { name: 'Save' })
    expect((saveButtons[0] as HTMLButtonElement).disabled).toBe(true)
  })

  it('lets root update model status with the current version and manage sources', async () => {
    const user = userEvent.setup()
    getAdminTenantModels.mockResolvedValue([makeRow({ tenant_id: 7 })])
    updateAdminTenantModel.mockResolvedValue(makeRow({ tenant_id: 7 }))
    upsertAdminTenantModelSource.mockResolvedValue({ id: 2 })
    renderCatalog(
      <TenantModelCatalog admin tenantId={7} title='Tenant model catalog' />
    )
    await screen.findByText('gpt-4o')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(updateAdminTenantModel).toHaveBeenCalled())
    expect(updateAdminTenantModel).toHaveBeenCalledWith(
      7,
      'gpt-4o',
      expect.objectContaining({
        status: 'listed',
        version: 3,
        root_locked: false,
      })
    )

    const providerInput = screen
      .getByText('Provider tenant ID')
      .parentElement?.querySelector('input')
    if (!providerInput) throw new Error('provider input not found')
    await user.type(providerInput, '15')
    await user.click(screen.getByRole('button', { name: 'Authorize source' }))
    await waitFor(() =>
      expect(upsertAdminTenantModelSource).toHaveBeenCalledWith(
        7,
        'gpt-4o',
        15,
        expect.objectContaining({ status: 'active' })
      )
    )
  })
})
