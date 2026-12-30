import { describe, expect, it } from 'vitest'

import { ROLE, getRoleLabelForUser, isTenantOwnerUser } from '@/lib/roles'

describe('role labels', () => {
  it('labels tenant owners separately from platform admins', () => {
    const tenantOwner = { role: ROLE.USER, is_management_account: true }
    expect(isTenantOwnerUser(tenantOwner)).toBe(true)
    expect(getRoleLabelForUser(tenantOwner)).toBe('Tenant Owner')
    expect(
      isTenantOwnerUser({ role: ROLE.ADMIN, is_management_account: true })
    ).toBe(false)
    expect(
      getRoleLabelForUser({ role: ROLE.ADMIN, is_management_account: true })
    ).toBe('Admin')
  })

  it('keeps standard labels for non-owner accounts', () => {
    expect(getRoleLabelForUser({ role: ROLE.USER })).toBe('User')
    expect(getRoleLabelForUser({ role: ROLE.ADMIN })).toBe('Admin')
    expect(getRoleLabelForUser({ role: ROLE.SUPER_ADMIN })).toBe('Super Admin')
  })
})
