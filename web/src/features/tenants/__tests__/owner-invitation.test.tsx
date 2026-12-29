import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { OwnerInvitation } from '../owner-invitation'

const verifyOwnerInvitation = vi.fn()
const activateOwnerInvitation = vi.fn()

vi.mock('../api', () => ({
  verifyOwnerInvitation: (...args: unknown[]) => verifyOwnerInvitation(...args),
  activateOwnerInvitation: (...args: unknown[]) =>
    activateOwnerInvitation(...args),
}))

let client: QueryClient

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  verifyOwnerInvitation.mockResolvedValue({
    email: 'owner@example.com',
    username: 'owner',
    expires_at: 0,
  })
  activateOwnerInvitation.mockResolvedValue({
    username: 'owner',
    email: 'owner@example.com',
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.clearAllMocks()
})

async function renderInvitation(token = 'valid-token') {
  const router = createRouter({
    routeTree: createRootRoute({
      component: () => <OwnerInvitation token={token} />,
    }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

describe('OwnerInvitation', () => {
  it('shows the invitation email and activates with a matching password', async () => {
    const user = userEvent.setup()
    await renderInvitation()

    expect(await screen.findByText('owner@example.com')).toBeVisible()
    await user.type(screen.getByLabelText('Password'), 'Str0ngPass!')
    await user.type(screen.getByLabelText('Confirm Password'), 'Str0ngPass!')
    await user.click(screen.getByRole('button', { name: 'Activate Account' }))

    await waitFor(() =>
      expect(activateOwnerInvitation).toHaveBeenCalledWith(
        'valid-token',
        'Str0ngPass!'
      )
    )
    expect(await screen.findByText('Account activated')).toBeVisible()
  })

  it('rejects mismatched passwords before calling the API', async () => {
    const user = userEvent.setup()
    await renderInvitation()

    await screen.findByText('owner@example.com')
    await user.type(screen.getByLabelText('Password'), 'Str0ngPass!')
    await user.type(screen.getByLabelText('Confirm Password'), 'Different1!')
    await user.click(screen.getByRole('button', { name: 'Activate Account' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Passwords do not match'
    )
    expect(activateOwnerInvitation).not.toHaveBeenCalled()
  })

  it('shows serviced errors for an expired invitation', async () => {
    verifyOwnerInvitation.mockRejectedValue(new Error('invitation expired'))
    await renderInvitation()

    expect(await screen.findByRole('alert')).toBeVisible()
  })
})
