import { describe, expect, it } from 'vitest'

import {
  canAccessPath,
  isTenantConsoleSection,
  isTenantOwnerConsole,
} from '@/lib/menu-capabilities'
import { ROLE } from '@/lib/roles'
import type { AuthUser } from '@/stores/auth-store'

function user(overrides: Partial<AuthUser>): AuthUser {
  return {
    id: 1,
    username: 'user',
    role: ROLE.USER,
    ...overrides,
  }
}

const tenantOwner = user({
  is_management_account: true,
  permissions: {
    admin_permissions: {
      tenant_brand: { read: true, write: true },
      tenant_settings: { read: true, write: true },
      tenant_user: { read: true },
      tenant_redemption: { read: true },
      tenant_report: { read: true },
      tenant_model: { read: true },
      channel: { read: true, write: true },
    },
  },
})

describe('tenant console capability rules', () => {
  it('recognises tenant owner accounts and sections', () => {
    expect(isTenantOwnerConsole(tenantOwner)).toBe(true)
    expect(isTenantOwnerConsole(user({ role: ROLE.ADMIN }))).toBe(false)
    expect(isTenantConsoleSection('brand')).toBe(true)
    expect(isTenantConsoleSection('unknown')).toBe(false)
  })

  it('allows owner console paths by permission and tenant type', () => {
    expect(canAccessPath(tenantOwner, '/tenant/brand')).toBe(true)
    expect(canAccessPath(tenantOwner, '/tenant/settings')).toBe(true)
    expect(
      canAccessPath(tenantOwner, '/tenant/channels', {
        tenant_type: 'compute_center',
      })
    ).toBe(true)
    expect(
      canAccessPath(tenantOwner, '/tenant/channels', {
        tenant_type: 'distributor',
      })
    ).toBe(false)
  })

  it('blocks platform-only and root-only paths for tenant owners and users', () => {
    expect(canAccessPath(tenantOwner, '/users')).toBe(false)
    expect(canAccessPath(tenantOwner, '/system-settings/site')).toBe(false)
    expect(canAccessPath(tenantOwner, '/tenants')).toBe(false)
    expect(canAccessPath(user({}), '/tenant/brand')).toBe(false)
    expect(canAccessPath(user({}), '/channels')).toBe(false)
  })

  it('grants platform admin paths and root-only paths correctly', () => {
    const platformAdmin = user({ role: ROLE.ADMIN })
    expect(canAccessPath(platformAdmin, '/users')).toBe(true)
    expect(canAccessPath(platformAdmin, '/channels')).toBe(true)
    expect(canAccessPath(platformAdmin, '/models/metadata')).toBe(false)
    expect(canAccessPath(platformAdmin, '/tenants')).toBe(false)
    expect(canAccessPath(platformAdmin, '/system-settings/site')).toBe(false)
    expect(
      canAccessPath(user({ role: ROLE.SUPER_ADMIN }), '/models/metadata')
    ).toBe(true)
    expect(canAccessPath(user({ role: ROLE.SUPER_ADMIN }), '/tenants')).toBe(true)
  })
})
