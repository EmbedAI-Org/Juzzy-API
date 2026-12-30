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

declare global {
  interface Window {
    __TENANT_CODE__?: string
  }
}

const TENANT_CODE_PATTERN = /^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$/

/** The path-mode tenant code injected by the server into index.html. */
export function tenantCode(): string {
  if (typeof window === 'undefined') return ''
  const injected = window.__TENANT_CODE__
  if (typeof injected === 'string' && TENANT_CODE_PATTERN.test(injected)) {
    return injected
  }
  return ''
}

/** URL base path for the current path-mode tenant, or '' for the platform. */
export function tenantBasePath(): string {
  const code = tenantCode()
  return code ? `/${code}` : ''
}

/** Prefix an absolute app/API path with the tenant base path. */
export function withTenantPath(path: string): string {
  const base = tenantBasePath()
  if (!base) return path
  if (!path) return base
  if (path === '/') return base
  if (path.startsWith('/')) return `${base}${path}`
  return `${base}/${path}`
}

/** Scope a localStorage key so tenants never share UI state. */
export function tenantScopedKey(base: string): string {
  const code = tenantCode()
  return code ? `${base}:tenant:${code}` : base
}

/** Scope a React Query key so tenants never share cached payloads. */
export function tenantScopedQueryKey<T extends readonly unknown[]>(
  key: T
): readonly [...T, string] | T {
  const code = tenantCode()
  if (!code) return key
  return [...key, code]
}

/** Build the tenant-scoped session hint cookie name matching the backend. */
export function sessionHintCookieName(): string {
  const code = tenantCode()
  if (!code) return 'new_api_has_session'
  return `new_api_has_session_${code.replaceAll('-', '_')}`
}
