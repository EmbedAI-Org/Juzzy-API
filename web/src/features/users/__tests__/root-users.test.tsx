import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { RootUsers } from '../root-users'

const listRootUsers = vi.fn()
const setRootUserStatus = vi.fn()
const resetRootUserPassword = vi.fn()
const listTenants = vi.fn()

vi.mock('../root-api', () => ({
  listRootUsers: (...args: unknown[]) => listRootUsers(...args),
  setRootUserStatus: (...args: unknown[]) => setRootUserStatus(...args),
  resetRootUserPassword: (...args: unknown[]) =>
    resetRootUserPassword(...args),
}))

vi.mock('@/features/tenants/api', () => ({
  listTenants: (...args: unknown[]) => listTenants(...args),
}))

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  listTenants.mockResolvedValue([
    {
      id: 2,
      code: 'acme',
      type: 'distributor',
      name: 'Acme',
      platform_name: 'Acme',
      logo_url: '',
      status: 1,
      active_domain_id: null,
      active_api_domain_id: null,
      brand_config: '',
      created_at: 0,
      updated_at: 0,
    },
  ])
  listRootUsers.mockResolvedValue({
    items: [
      {
        id: 1,
        username: 'root',
        role: 100,
        status: 1,
        quota: 0,
        tenant_id: 1,
        tenant_code: 'platform',
        tenant_name: 'Platform',
        tenant_type: 'platform',
        tenant_identity: 'superadmin',
        is_root: true,
      },
      {
        id: 8,
        username: 'acmeowner',
        email: 'owner@acme.test',
        role: 1,
        status: 1,
        quota: 6250000,
        tenant_id: 2,
        tenant_code: 'acme',
        tenant_name: 'Acme',
        tenant_type: 'distributor',
        tenant_identity: 'owner',
        is_root: false,
      },
      {
        id: 9,
        username: 'member1',
        role: 1,
        status: 2,
        quota: 5,
        tenant_id: 2,
        tenant_code: 'acme',
        tenant_name: 'Acme',
        tenant_type: 'distributor',
        tenant_identity: 'member',
        is_root: false,
      },
    ],
    total: 3,
  })
  setRootUserStatus.mockResolvedValue(undefined)
  resetRootUserPassword.mockResolvedValue(undefined)
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.clearAllMocks()
})

function renderUsers() {
  return render(
    <QueryClientProvider client={client}>
      <RootUsers />
    </QueryClientProvider>
  )
}

describe('RootUsers', () => {
  it('renders tenant identity labels and toggles user status', async () => {
    const user = userEvent.setup()
    renderUsers()
    await screen.findByText('acmeowner')
    expect(screen.getByText('Super administrator')).toBeTruthy()
    expect(screen.getByText('Tenant Owner')).toBeTruthy()
    expect(screen.getByText('Member')).toBeTruthy()
    expect(screen.getByText('owner@acme.test')).toBeTruthy()
    expect(screen.getByText('¥12.5')).toBeTruthy()
    expect(screen.queryByText('6250000')).toBeNull()

    const disableButtons = screen.getAllByRole('button', { name: 'Disable' })
    await user.click(disableButtons[1])
    await waitFor(() =>
      expect(setRootUserStatus).toHaveBeenCalledWith(8, 2)
    )
    expect(screen.getByRole('button', { name: 'Enable' })).toBeTruthy()
  })

  it('resets a user password and clears the form', async () => {
    const user = userEvent.setup()
    renderUsers()
    await screen.findByText('acmeowner')
    const resetButtons = screen.getAllByRole('button', {
      name: 'Reset password',
    })
    await user.click(resetButtons[1])
    expect(screen.getByText(/Reset password for/)).toBeTruthy()
    const passwordInput = document.querySelector(
      'input[type="password"]'
    ) as HTMLInputElement
    await user.type(passwordInput, 'N3wStr0ngPass!2026')
    await user.click(screen.getByRole('button', { name: 'Confirm reset' }))
    await waitFor(() =>
      expect(resetRootUserPassword).toHaveBeenCalledWith(
        8,
        'N3wStr0ngPass!2026'
      )
    )
    await waitFor(() =>
      expect(screen.queryByText(/Reset password for/)).toBeNull()
    )
  })
})
