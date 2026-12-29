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
import { describe, expect, it } from 'vitest'

import { formatQuotaWithCurrency } from '@/lib/currency'

import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '../system-config-store'

describe('system config production defaults', () => {
  it('uses CNY as the deployment currency', () => {
    expect(DEFAULT_CURRENCY_CONFIG.quotaDisplayType).toBe('CNY')
    expect(DEFAULT_CURRENCY_CONFIG.quotaPerUnit).toBe(500000)
  })

  it('formats 500000 quota as exactly one CNY after loading deployment defaults', () => {
    useSystemConfigStore.getState().setConfig({
      currency: { ...DEFAULT_CURRENCY_CONFIG },
    })
    expect(
      formatQuotaWithCurrency(500000, {
        locale: 'en-US',
        showSymbol: true,
      })
    ).toBe('¥1')
  })

  it('namespaces persisted configuration by the current host', () => {
    const options = useSystemConfigStore.persist.getOptions()
    expect(options.name).toBe(`system-config-storage:${window.location.host}`)
  })
})
