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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { TokenPricePolicySettings } from '../token-price-policy-settings'

function renderPanel() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <TokenPricePolicySettings />
    </QueryClientProvider>
  )
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('TokenPricePolicySettings', () => {
  it('loads policies without per-row delete, preserves task_token rows, clears optional cr, and filters', async () => {
    const user = userEvent.setup()
    const getSpy = vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: {
          items: [
            {
              id: 1,
              model_name: 'gpt-4o',
              price_item: 'p',
              min_price: '1.000000',
              max_price: '50.000000',
              status: 'active',
              row_version: 2,
            },
            {
              id: 2,
              model_name: 'gpt-4o',
              price_item: 'c',
              min_price: '2.000000',
              max_price: '80.000000',
              status: 'active',
              row_version: 1,
            },
            {
              id: 3,
              model_name: 'gpt-4o',
              price_item: 'cr',
              min_price: '0.500000',
              max_price: '10.000000',
              status: 'active',
              row_version: 1,
            },
            {
              id: 4,
              model_name: 'gpt-4o',
              price_item: 'task_token:video',
              min_price: '5.000000',
              max_price: '20.000000',
              status: 'active',
              row_version: 1,
            },
          ],
          token_price_policy_version: 'abcdef1234567890',
        },
      },
    })
    const putSpy = vi.spyOn(api, 'put').mockResolvedValue({
      data: {
        success: true,
        data: {
          items: [],
          token_price_policy_version: 'fedcba9876543210',
        },
      },
    })

    renderPanel()

    expect(await screen.findByText('gpt-4o')).toBeVisible()
    expect(screen.getByText('¥1')).toBeVisible()
    expect(screen.getByText('¥50')).toBeVisible()
    expect(screen.getByText(/abcdef123456/)).toBeVisible()
    // No per-row Delete button should exist
    expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull()

    // Click Edit on model group, clear optional cr bound, preserve task_token:video, and save
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    await user.clear(screen.getByLabelText('Cache read (cr) Min (CNY / 1M)'))
    await user.clear(screen.getByLabelText('Cache read (cr) Max (CNY / 1M)'))
    await user.click(screen.getByRole('button', { name: 'Save model bounds' }))

    await waitFor(() =>
      expect(putSpy).toHaveBeenCalledWith(
        '/api/option/model_price_policies/batch',
        expect.objectContaining({
          model_name: 'gpt-4o',
          items: expect.arrayContaining([
            {
              price_item: 'p',
              min_price: '1.000000',
              max_price: '50.000000',
              status: 'active',
            },
            {
              price_item: 'c',
              min_price: '2.000000',
              max_price: '80.000000',
              status: 'active',
            },
            {
              price_item: 'cr',
              min_price: '',
              max_price: '',
              status: 'active',
            },
            {
              price_item: 'task_token:video',
              min_price: '5.000000',
              max_price: '20.000000',
              status: 'active',
            },
          ]),
        })
      )
    )

    // Filter by model
    await user.type(screen.getByLabelText('Filter by model'), 'gpt-4o')
    await user.click(screen.getByRole('button', { name: 'Search' }))
    await waitFor(() =>
      expect(getSpy).toHaveBeenCalledWith('/api/option/model_price_policies', {
        params: { model_name: 'gpt-4o' },
      })
    )
  })

  it('requires both p and c, blocks half-filled optional item, and surfaces backend errors', async () => {
    const user = userEvent.setup()
    vi.spyOn(api, 'get').mockResolvedValue({
      data: {
        success: true,
        data: { items: [], token_price_policy_version: '' },
      },
    })
    const putSpy = vi.spyOn(api, 'put').mockRejectedValue({
      response: {
        data: {
          success: false,
          message:
            'model gpt-4o price item p: price must be non-negative (actual -1..-1, allowed 0..10)',
        },
      },
    })

    renderPanel()
    expect(
      await screen.findByText('No token price bounds configured')
    ).toBeVisible()

    // Missing c should be blocked locally
    await user.type(screen.getByLabelText('Model name'), 'gpt-4o')
    await user.type(
      screen.getByLabelText('Prompt token (p) Min (CNY / 1M)'),
      '-1'
    )
    await user.type(
      screen.getByLabelText('Prompt token (p) Max (CNY / 1M)'),
      '10'
    )
    await user.click(screen.getByRole('button', { name: 'Save model bounds' }))
    expect(putSpy).not.toHaveBeenCalled()
    expect(
      screen.getByText(/Both minimum and maximum CNY prices are required/)
    ).toBeVisible()

    // Fill c, but half-fill cr -> blocked locally
    await user.type(
      screen.getByLabelText('Completion token (c) Min (CNY / 1M)'),
      '2'
    )
    await user.type(
      screen.getByLabelText('Completion token (c) Max (CNY / 1M)'),
      '20'
    )
    await user.type(
      screen.getByLabelText('Cache read (cr) Min (CNY / 1M)'),
      '0.5'
    )
    await user.click(screen.getByRole('button', { name: 'Save model bounds' }))
    expect(putSpy).not.toHaveBeenCalled()
    expect(
      screen.getByText(/must have both minimum and maximum prices/)
    ).toBeVisible()

    // Clear cr and submit to hit backend error
    await user.clear(screen.getByLabelText('Cache read (cr) Min (CNY / 1M)'))
    await user.click(screen.getByRole('button', { name: 'Save model bounds' }))

    expect(
      await screen.findByText(
        /model gpt-4o price item p: price must be non-negative/
      )
    ).toBeVisible()
  })
})
