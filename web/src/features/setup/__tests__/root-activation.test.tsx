/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { RootActivationWizard } from '../root-activation'

const { navigate } = vi.hoisted(() => ({ navigate: vi.fn() }))
vi.mock('@tanstack/react-router', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@tanstack/react-router')>()
  return { ...actual, useNavigate: () => navigate }
})
vi.mock('@/lib/api', () => ({ api: { post: vi.fn() } }))

function renderWizard() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  const view = render(
    <QueryClientProvider client={queryClient}>
      <RootActivationWizard />
    </QueryClientProvider>
  )
  return { ...view, queryClient }
}

async function claimToken(user: ReturnType<typeof userEvent.setup>) {
  await user.type(screen.getByLabelText('One-time activation token'), 'token-123')
  await user.click(screen.getByRole('button', { name: 'Continue to credentials' }))
  await screen.findByLabelText('New root password')
}

describe('RootActivationWizard', () => {
  beforeEach(() => {
    vi.mocked(api.post).mockReset()
    navigate.mockReset()
    window.localStorage.clear()
    window.history.replaceState({}, '', '/setup/root/activate')
  })

  it('keeps activation secrets in memory while completing the three-step flow', async () => {
    const user = userEvent.setup()
    const password = 'Correct-Horse-123!'
    vi.mocked(api.post)
      .mockResolvedValueOnce({
        data: {
          success: true,
          message: '',
          data: { csrf_token: 'csrf-123', expires_at: 2000 },
        },
      })
      .mockResolvedValueOnce({
        data: {
          success: true,
          message: '',
          data: {
            flow_token: 'flow-123',
            secret: 'TOTPSECRET',
            qr_code_data: 'otpauth://totp/root?secret=TOTPSECRET',
            backup_codes: ['backup-one', 'backup-two'],
            expires_at: 2000,
          },
        },
      })
      .mockResolvedValueOnce({ data: { success: true, message: '', data: null } })
    const view = renderWizard()

    await claimToken(user)
    await user.type(screen.getByLabelText('New root password'), password)
    await user.type(screen.getByLabelText('Confirm password'), password)
    await user.click(
      screen.getByRole('button', { name: 'Set password and enroll authenticator' })
    )

    await screen.findByText('Setup Two-Factor Authentication')
    expect(screen.getByText('TOTPSECRET')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Next' }))
    expect(screen.getByText('backup-one')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Next' }))
    await user.type(screen.getByLabelText('Verification Code'), '123456')
    await user.click(screen.getByRole('button', { name: 'Enable 2FA' }))

    await waitFor(() =>
      expect(navigate).toHaveBeenCalledWith({ to: '/sign-in', replace: true })
    )
    expect(vi.mocked(api.post).mock.calls.map((call) => call[0])).toEqual([
      '/api/setup/root/claim',
      '/api/setup/root/enroll',
      '/api/setup/root/activate',
    ])
    expect(vi.mocked(api.post).mock.calls[1][1]).toEqual({
      csrf_token: 'csrf-123',
      password,
    })
    expect(vi.mocked(api.post).mock.calls[2][1]).toEqual({
      csrf_token: 'csrf-123',
      flow_token: 'flow-123',
      code: '123456',
    })
    expect(window.location.href).not.toContain('token-123')
    expect(window.location.href).not.toContain(password)
    for (const key of Object.keys(window.localStorage)) {
      expect(window.localStorage.getItem(key)).not.toContain('token-123')
      expect(window.localStorage.getItem(key)).not.toContain(password)
      expect(window.localStorage.getItem(key)).not.toContain('TOTPSECRET')
    }
    view.unmount()
  })

  it('blocks enrollment when password confirmation does not match', async () => {
    const user = userEvent.setup()
    vi.mocked(api.post).mockResolvedValueOnce({
      data: {
        success: true,
        message: '',
        data: { csrf_token: 'csrf-123', expires_at: 2000 },
      },
    })
    renderWizard()
    await claimToken(user)
    await user.type(screen.getByLabelText('New root password'), 'Password-123!')
    await user.type(screen.getByLabelText('Confirm password'), 'Different-123!')
    await user.click(
      screen.getByRole('button', { name: 'Set password and enroll authenticator' })
    )

    expect(await screen.findByText('Passwords do not match')).toBeInTheDocument()
    expect(api.post).toHaveBeenCalledTimes(1)
  })
})
