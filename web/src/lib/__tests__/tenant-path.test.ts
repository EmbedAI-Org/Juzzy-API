import { afterEach, describe, expect, it } from 'vitest'

import {
  sessionHintCookieName,
  tenantBasePath,
  tenantCode,
  tenantScopedKey,
  tenantScopedQueryKey,
  withTenantPath,
} from '../tenant-path'

function setTenantCode(code: string | undefined): void {
  if (code === undefined) {
    delete window.__TENANT_CODE__
  } else {
    window.__TENANT_CODE__ = code
  }
}

afterEach(() => {
  setTenantCode(undefined)
})

describe('tenant path helpers', () => {
  it('keeps platform paths unscoped without an injected code', () => {
    setTenantCode(undefined)
    expect(tenantCode()).toBe('')
    expect(tenantBasePath()).toBe('')
    expect(withTenantPath('/api/status')).toBe('/api/status')
    expect(tenantScopedKey('status')).toBe('status')
    expect(tenantScopedQueryKey(['status'])).toEqual(['status'])
    expect(sessionHintCookieName()).toBe('new_api_has_session')
  })

  it('prefixes paths and scopes keys for a path-mode tenant', () => {
    setTenantCode('my-tenant')
    expect(tenantCode()).toBe('my-tenant')
    expect(tenantBasePath()).toBe('/my-tenant')
    expect(withTenantPath('/api/status')).toBe('/my-tenant/api/status')
    expect(withTenantPath('/')).toBe('/my-tenant')
    expect(withTenantPath('v1/chat/completions')).toBe(
      '/my-tenant/v1/chat/completions'
    )
    expect(tenantScopedKey('status:host')).toBe('status:host:tenant:my-tenant')
    expect(tenantScopedQueryKey(['status'])).toEqual(['status', 'my-tenant'])
    expect(sessionHintCookieName()).toBe('new_api_has_session_my_tenant')
  })

  it('ignores malformed injected codes', () => {
    setTenantCode('../platform')
    expect(tenantCode()).toBe('')
    expect(tenantBasePath()).toBe('')
  })
})
