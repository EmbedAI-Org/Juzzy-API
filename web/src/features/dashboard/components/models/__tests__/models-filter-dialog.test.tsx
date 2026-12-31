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
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'

import { DEFAULT_DASHBOARD_CHART_PREFERENCES } from '@/features/dashboard/constants'
import {
  buildDefaultDashboardFilters,
  buildQueryParams,
} from '@/features/dashboard/lib'

import { ModelsFilter } from '../models-filter-dialog'

beforeAll(() => {
  if (typeof Element.prototype.getAnimations !== 'function') {
    Element.prototype.getAnimations = () => []
  }
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('ModelsFilter client_source filter', () => {
  it('omits client_source by default and passes playground when selected', async () => {
    const user = userEvent.setup()
    const onFilterChange = vi.fn()
    const onReset = vi.fn()
    const initial = buildDefaultDashboardFilters(
      DEFAULT_DASHBOARD_CHART_PREFERENCES
    )

    render(
      <ModelsFilter
        preferences={DEFAULT_DASHBOARD_CHART_PREFERENCES}
        currentFilters={initial}
        onFilterChange={onFilterChange}
        onReset={onReset}
      />
    )

    await user.click(screen.getByRole('button', { name: 'Filter' }))
    await user.click(screen.getByRole('combobox', { name: 'Client Source' }))
    await user.click(screen.getByRole('option', { name: 'Playground' }))
    await user.click(screen.getByRole('button', { name: 'Apply Filters' }))

    expect(onFilterChange).toHaveBeenCalledTimes(1)
    expect(onFilterChange.mock.calls[0][0]).toMatchObject({
      client_source: 'playground',
    })
  })

  it('hides client_source selector when showClientSource is false (Flow tab)', async () => {
    const user = userEvent.setup()
    const initial = buildDefaultDashboardFilters(
      DEFAULT_DASHBOARD_CHART_PREFERENCES
    )

    render(
      <ModelsFilter
        preferences={DEFAULT_DASHBOARD_CHART_PREFERENCES}
        currentFilters={initial}
        onFilterChange={vi.fn()}
        onReset={vi.fn()}
        showClientSource={false}
      />
    )

    await user.click(screen.getByRole('button', { name: 'Filter' }))
    expect(
      screen.queryByRole('combobox', { name: 'Client Source' })
    ).not.toBeInTheDocument()
  })

  it('includes client_source in buildQueryParams only when non-empty', () => {
    const range = { start_timestamp: 1000, end_timestamp: 2000 }
    expect(
      buildQueryParams(range, { time_granularity: 'hour' })
    ).not.toHaveProperty('client_source')
    expect(
      buildQueryParams(range, {
        time_granularity: 'hour',
        client_source: 'playground',
      })
    ).toEqual({
      start_timestamp: 1000,
      end_timestamp: 2000,
      default_time: 'hour',
      client_source: 'playground',
    })
  })
})
