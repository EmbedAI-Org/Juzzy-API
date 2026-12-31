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

import { SettlementRulesCard } from '../settlement-rules-card'

function renderCard(tenantId = 2) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  return render(
    <QueryClientProvider client={client}>
      <SettlementRulesCard tenantId={tenantId} />
    </QueryClientProvider>
  )
}

function mockRulesPayload() {
  return {
    data: {
      success: true,
      data: {
        tenant_id: 2,
        default_rule: {
          scope: {
            id: 10,
            tenant_id: 2,
            rule_type: 'default',
            scope_key: 'tenant:2:default',
            status: 'active',
          },
          current_rule: {
            rule: {
              id: 101,
              scope_id: 10,
              valid_from: 1700000000,
              valid_to: null,
              version: 2,
              status: 'active',
              created_at: 1700000000,
            },
            items: [
              {
                id: 1,
                rule_id: 101,
                beneficiary_id: 1,
                ratio_bps: 3000,
                sort_order: 0,
                created_at: 1700000000,
              },
              {
                id: 2,
                rule_id: 101,
                beneficiary_id: 2,
                ratio_bps: 7000,
                sort_order: 1,
                created_at: 1700000000,
              },
            ],
            beneficiaries: [],
          },
          history: [
            {
              rule: {
                id: 100,
                scope_id: 10,
                valid_from: 1690000000,
                valid_to: 1700000000,
                version: 1,
                status: 'archived',
                created_at: 1690000000,
              },
              items: [
                {
                  id: 1,
                  rule_id: 100,
                  beneficiary_id: 1,
                  ratio_bps: 10000,
                  sort_order: 0,
                  created_at: 1690000000,
                },
              ],
              beneficiaries: [],
            },
          ],
        },
        exclusive_rules: [
          {
            scope: {
              id: 20,
              tenant_id: 2,
              rule_type: 'model_provider',
              scope_key: 'tenant:2:model:Coria3.6:provider:3',
              model_name: 'Coria3.6',
              provider_tenant_id: 3,
              specificity: 2,
              status: 'active',
              created_at: 1700000000,
            },
            provider_code: 'supply01',
            provider_name: 'Supply Center 01',
            provider_type: 'compute_center',
            current_rule: {
              rule: {
                id: 201,
                scope_id: 20,
                valid_from: 1700000000,
                valid_to: null,
                version: 1,
                status: 'active',
                created_at: 1700000000,
              },
              items: [
                {
                  id: 3,
                  rule_id: 201,
                  beneficiary_id: 1,
                  ratio_bps: 2000,
                  sort_order: 0,
                  created_at: 1700000000,
                },
                {
                  id: 4,
                  rule_id: 201,
                  beneficiary_id: 3,
                  ratio_bps: 8000,
                  sort_order: 1,
                  created_at: 1700000000,
                },
              ],
              beneficiaries: [],
            },
            history: [],
          },
        ],
        options: {
          providers: [
            {
              id: 3,
              code: 'supply01',
              name: 'Supply Center 01',
              type: 'compute_center',
            },
          ],
          models: ['Coria3.6', 'gpt-4o'],
          beneficiaries: [
            {
              id: 1,
              type: 'platform',
              code: 'platform',
              tenant_id: 1,
              investor_ref: '',
              status: 'active',
              created_at: 1690000000,
            },
            {
              id: 2,
              type: 'distributor',
              code: 'dist01',
              tenant_id: 2,
              investor_ref: '',
              status: 'active',
              created_at: 1690000000,
            },
            {
              id: 3,
              type: 'compute_center',
              code: 'supply01',
              tenant_id: 3,
              investor_ref: '',
              status: 'active',
              created_at: 1690000000,
            },
          ],
        },
      },
    },
  }
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('SettlementRulesCard', () => {
  it('saves default rule immediately without valid_from and shows read-only history', async () => {
    const user = userEvent.setup()
    vi.spyOn(api, 'get').mockResolvedValue(mockRulesPayload())
    const putSpy = vi.spyOn(api, 'put').mockResolvedValue({
      data: { success: true, data: {} },
    })

    renderCard(2)

    expect(await screen.findByText(/v2/)).toBeVisible()
    expect(screen.getByText('Version history (read-only)')).toBeVisible()

    const ratioInputs = screen.getAllByLabelText('Ratio (bps)')
    await user.clear(ratioInputs[0])
    await user.type(ratioInputs[0], '4000')
    await user.clear(ratioInputs[1])
    await user.type(ratioInputs[1], '6000')

    await user.click(screen.getByRole('button', { name: 'Save default rule' }))

    await waitFor(() =>
      expect(putSpy).toHaveBeenCalledWith(
        '/api/admin/tenants/2/settlement-rules/default',
        {
          items: [
            { beneficiary_id: 1, ratio_bps: 4000 },
            { beneficiary_id: 2, ratio_bps: 6000 },
          ],
        }
      )
    )
  })

  it('edits an existing exclusive scope with scope_id and locks its identity', async () => {
    const user = userEvent.setup()
    vi.spyOn(api, 'get').mockResolvedValue(mockRulesPayload())
    const postSpy = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: {} },
    })

    renderCard(2)
    await screen.findByText(/v2/)

    await user.click(screen.getByRole('tab', { name: /Exclusive Rules/ }))
    await user.click(screen.getByRole('button', { name: 'Edit' }))

    expect(
      screen.getByRole('combobox', { name: 'Compute Center / Provider' })
    ).toBeDisabled()
    expect(screen.getByRole('combobox', { name: 'Model' })).toBeDisabled()
    expect(
      screen.getByText(
        'Editing an existing scope: provider and model are locked. Cancel to create a new scope.'
      )
    ).toBeVisible()

    const ratioInputs = screen.getAllByLabelText('Ratio (bps)')
    await user.clear(ratioInputs[0])
    await user.type(ratioInputs[0], '3000')
    await user.clear(ratioInputs[1])
    await user.type(ratioInputs[1], '7000')
    await user.click(screen.getByRole('button', { name: 'Save exclusive rule' }))

    await waitFor(() =>
      expect(postSpy).toHaveBeenCalledWith(
        '/api/admin/tenants/2/settlement-rules/exclusive',
        {
          scope_id: 20,
          provider_tenant_id: 3,
          model_name: 'Coria3.6',
          items: [
            { beneficiary_id: 1, ratio_bps: 3000 },
            { beneficiary_id: 3, ratio_bps: 7000 },
          ],
        }
      )
    )
  })

  it('edits exclusive rule, confirms disable, and surfaces 409 affected_models', async () => {
    const user = userEvent.setup()
    vi.spyOn(api, 'get').mockResolvedValue(mockRulesPayload())
    const postSpy = vi.spyOn(api, 'post').mockRejectedValueOnce({
      response: {
        status: 409,
        data: {
          success: false,
          message: 'disabling settlement rule would leave active model sources without rule coverage',
          affected_models: ['Coria3.6'],
        },
      },
    })

    renderCard(2)
    await screen.findByText(/v2/)

    await user.click(screen.getByRole('tab', { name: /Exclusive Rules/ }))
    expect(await screen.findByText('Supply Center 01')).toBeVisible()
    expect(screen.getByText('Coria3.6')).toBeVisible()

    // Two-step disable confirmation
    await user.click(screen.getByRole('button', { name: 'Disable' }))
    await user.click(screen.getByRole('button', { name: 'Confirm disable' }))

    await waitFor(() =>
      expect(postSpy).toHaveBeenCalledWith(
        '/api/admin/tenants/2/settlement-rules/exclusive/20/disable'
      )
    )
    expect(await screen.findByText(/Affected models: Coria3.6/)).toBeVisible()
  })
})
