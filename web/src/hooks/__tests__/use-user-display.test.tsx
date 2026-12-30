import { renderHook } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { ROLE } from '@/lib/roles'
import type { AuthUser } from '@/stores/auth-store'

import { useUserDisplay } from '../use-user-display'

function authUser(overrides: Partial<AuthUser> = {}): AuthUser {
  return {
    id: 7,
    username: 'owner',
    role: ROLE.USER,
    ...overrides,
  }
}

describe('useUserDisplay role label', () => {
  it('shows Tenant Owner for tenant owner accounts', () => {
    const { result } = renderHook(() =>
      useUserDisplay(authUser({ is_management_account: true }))
    )
    expect(result.current.roleLabel).toBe('Tenant Owner')
  })

  it('keeps global labels for ordinary users, admins and roots', () => {
    expect(
      renderHook(() => useUserDisplay(authUser())).result.current.roleLabel
    ).toBe('User')
    expect(
      renderHook(() =>
        useUserDisplay(
          authUser({ role: ROLE.ADMIN, is_management_account: true })
        )
      ).result.current.roleLabel
    ).toBe('Admin')
    expect(
      renderHook(() => useUserDisplay(authUser({ role: ROLE.SUPER_ADMIN })))
        .result.current.roleLabel
    ).toBe('Super Admin')
  })
})
