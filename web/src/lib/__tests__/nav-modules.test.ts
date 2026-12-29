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

import {
  getModuleAccessFromStatus,
  parseHeaderNavModulesFromStatus,
} from '../nav-modules'

describe('tenant header navigation status', () => {
  it('parses JSON-encoded HeaderNavModules returned by the status endpoint', () => {
    const status = {
      HeaderNavModules: JSON.stringify({
        home: true,
        about: true,
        docs: false,
        pricing: { enabled: false, requireAuth: true },
      }),
    }
    const parsed = parseHeaderNavModulesFromStatus(status)
    expect(parsed.home).toBe(true)
    expect(parsed.about).toBe(true)
    expect(parsed.docs).toBe(false)
    expect(parsed.pricing).toEqual({ enabled: false, requireAuth: true })
    expect(getModuleAccessFromStatus(status, 'pricing')).toEqual({
      enabled: false,
      requireAuth: true,
    })
  })
})
