import { hasPermission } from '@/lib/admin-permissions'
import { ROLE } from '@/lib/roles'
import type { AuthUser } from '@/stores/auth-store'

export interface RouteCapability {
  resource: string
  action: string
}

export interface RouteAccessRule {
  prefix: string
  rootOnly?: boolean
  platformAdminOnly?: boolean
  tenantOwnerOnly?: boolean
  capability?: RouteCapability
  tenantTypes?: string[]
}

export const TENANT_CONSOLE_ROUTES = [
  'brand',
  'settings',
  'users',
  'redemptions',
  'reports',
  'models',
  'channels',
] as const

export type TenantConsoleSection = (typeof TENANT_CONSOLE_ROUTES)[number]

export function isTenantConsoleSection(
  value: string
): value is TenantConsoleSection {
  return (TENANT_CONSOLE_ROUTES as readonly string[]).includes(value)
}

const ROUTE_ACCESS_RULES: RouteAccessRule[] = [
  { prefix: '/tenants', rootOnly: true },
  {
    prefix: '/tenant/brand',
    tenantOwnerOnly: true,
    capability: { resource: 'tenant_brand', action: 'read' },
  },
  {
    prefix: '/tenant/settings',
    tenantOwnerOnly: true,
    capability: { resource: 'tenant_settings', action: 'read' },
  },
  {
    prefix: '/tenant/users',
    tenantOwnerOnly: true,
    capability: { resource: 'tenant_user', action: 'read' },
  },
  {
    prefix: '/tenant/redemptions',
    tenantOwnerOnly: true,
    capability: { resource: 'tenant_redemption', action: 'read' },
  },
  {
    prefix: '/tenant/reports',
    tenantOwnerOnly: true,
    capability: { resource: 'tenant_report', action: 'read' },
  },
  {
    prefix: '/tenant/models',
    tenantOwnerOnly: true,
    capability: { resource: 'tenant_model', action: 'read' },
  },
  {
    prefix: '/tenant/channels',
    tenantOwnerOnly: true,
    capability: { resource: 'channel', action: 'read' },
    tenantTypes: ['compute_center'],
  },
  { prefix: '/channels', platformAdminOnly: true },
  { prefix: '/models', platformAdminOnly: true },
  { prefix: '/users', platformAdminOnly: true },
  { prefix: '/redemption-codes', platformAdminOnly: true },
  { prefix: '/subscriptions', platformAdminOnly: true },
  { prefix: '/system-info', rootOnly: true },
  { prefix: '/task-plugins', rootOnly: true },
  { prefix: '/request-processing', rootOnly: true },
  { prefix: '/system-settings', rootOnly: true },
]

export function isTenantOwnerConsole(
  user: AuthUser | null | undefined
): boolean {
  if (!user) return false
  if (user.role >= ROLE.ADMIN) return false
  return user.is_management_account === true
}

function matchesPrefix(pathname: string, prefix: string): boolean {
  return pathname === prefix || pathname.startsWith(`${prefix}/`)
}

export function matchRouteAccessRule(
  pathname: string
): RouteAccessRule | undefined {
  let matched: RouteAccessRule | undefined
  for (const rule of ROUTE_ACCESS_RULES) {
    if (!matchesPrefix(pathname, rule.prefix)) continue
    if (!matched || rule.prefix.length > matched.prefix.length) {
      matched = rule
    }
  }
  return matched
}

export function canAccessPath(
  user: AuthUser | null | undefined,
  pathname: string,
  status?: Record<string, unknown> | null
): boolean {
  if (!user) return false
  if (user.role === ROLE.SUPER_ADMIN) return true
  const rule = matchRouteAccessRule(pathname)
  if (!rule) return true
  if (rule.rootOnly) return false
  if (rule.platformAdminOnly) {
    return user.role >= ROLE.ADMIN && !isTenantOwnerConsole(user)
  }
  if (rule.tenantOwnerOnly) {
    if (!isTenantOwnerConsole(user)) return false
    if (rule.capability) {
      if (
        !hasPermission(user, rule.capability.resource, rule.capability.action)
      ) {
        return false
      }
    }
    if (rule.tenantTypes && rule.tenantTypes.length > 0) {
      const tenantType = status?.tenant_type
      if (
        typeof tenantType === 'string' &&
        tenantType !== '' &&
        !rule.tenantTypes.includes(tenantType)
      ) {
        return false
      }
    }
    return true
  }
  if (rule.capability) {
    return hasPermission(user, rule.capability.resource, rule.capability.action)
  }
  return true
}
