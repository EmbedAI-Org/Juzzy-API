import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { useTopNavLinks } from '../use-top-nav-links'

const useStatusMock = vi.fn()

vi.mock('@/hooks/use-status', () => ({
  useStatus: () => useStatusMock(),
}))

vi.mock('@/stores/auth-store', () => ({
  useAuthStore: () => ({ auth: { user: null } }),
}))

const baseStatus = {
  HeaderNavModules: JSON.stringify({
    home: false,
    console: false,
    pricing: { enabled: false },
    rankings: { enabled: false },
    docs: true,
    about: false,
  }),
}

function docsLinkFor(status: Record<string, unknown>) {
  useStatusMock.mockReturnValue({ status, loading: false, error: null })
  const { result } = renderHook(() => useTopNavLinks())
  return result.current.find((link) => link.title === 'Docs')
}

beforeEach(() => {
  useStatusMock.mockReset()
})

describe('useTopNavLinks docs link', () => {
  it('hides Docs when the tenant explicitly clears docs_link', () => {
    expect(docsLinkFor({ ...baseStatus, docs_link: '' })).toBeUndefined()
    expect(docsLinkFor({ ...baseStatus, docs_link: '   ' })).toBeUndefined()
  })

  it('keeps the default internal Docs link when docs_link is absent', () => {
    expect(docsLinkFor(baseStatus)).toMatchObject({ href: '/docs' })
  })

  it('uses the configured external docs link', () => {
    expect(
      docsLinkFor({ ...baseStatus, docs_link: ' https://docs.example.com ' })
    ).toEqual({
      title: 'Docs',
      href: 'https://docs.example.com',
      external: true,
    })
  })
})
