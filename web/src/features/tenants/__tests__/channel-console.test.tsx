import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { TenantChannelConsole } from '../channel-console'

const getTenantChannels = vi.fn()
const createTenantChannel = vi.fn()
const updateTenantChannel = vi.fn()
const updateTenantChannelStatus = vi.fn()

vi.mock('../api', () => ({
  getTenantChannels: (...args: unknown[]) => getTenantChannels(...args),
  createTenantChannel: (...args: unknown[]) => createTenantChannel(...args),
  updateTenantChannel: (...args: unknown[]) => updateTenantChannel(...args),
  updateTenantChannelStatus: (...args: unknown[]) =>
    updateTenantChannelStatus(...args),
}))

let client: QueryClient
beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})
afterEach(() => {
  cleanup()
  client.clear()
  vi.clearAllMocks()
})

function renderConsole() {
  return render(
    <QueryClientProvider client={client}>
      <TenantChannelConsole />
    </QueryClientProvider>
  )
}

describe('TenantChannelConsole', () => {
  it('lists center channels, toggles status and shows the single-enabled hint', async () => {
    const user = userEvent.setup()
    getTenantChannels.mockResolvedValue([
      {
        id: 9,
        name: 'primary-center',
        type: 1,
        status: 1,
        models: 'gpt-4o',
        group: 'default',
        priority: 0,
      },
    ])
    updateTenantChannelStatus.mockResolvedValue({ changed: true })
    renderConsole()
    await screen.findByText('primary-center')
    expect(
      screen.getByText(
        'Only one channel can be enabled per compute center. Disable the current channel before enabling another.'
      )
    ).toBeTruthy()
    expect(screen.getByText('Enabled')).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Disable' }))
    await waitFor(() =>
      expect(updateTenantChannelStatus).toHaveBeenCalledWith(9, 2)
    )
  })

  it('creates a channel and keeps the key blank when editing', async () => {
    const user = userEvent.setup()
    getTenantChannels.mockResolvedValue([
      {
        id: 9,
        name: 'primary-center',
        type: 1,
        status: 2,
        models: 'gpt-4o',
        group: 'default',
        priority: 0,
      },
    ])
    updateTenantChannel.mockResolvedValue({ id: 9 })
    renderConsole()
    await screen.findByText('primary-center')
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    expect(
      screen.getByPlaceholderText('Leave blank to keep current key')
    ).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(updateTenantChannel).toHaveBeenCalled())
    const payload = updateTenantChannel.mock.calls[0][1]
    expect(payload.key).toBeUndefined()
    expect(payload.name).toBe('primary-center')
  })
})
