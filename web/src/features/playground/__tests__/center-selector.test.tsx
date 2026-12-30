import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { usePlaygroundCenters } from '../hooks/use-playground-centers'

const getUserModelCenters = vi.fn()

vi.mock('../api', () => ({
  getUserModelCenters: (...args: unknown[]) => getUserModelCenters(...args),
}))

let client: QueryClient
beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.clearAllMocks()
  delete window.__TENANT_CODE__
})

function wrapper({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={client}>{children}</QueryClientProvider>
}

describe('usePlaygroundCenters', () => {
  it('shows the center selector on the platform and clears stale selections', async () => {
    const updateConfig = vi.fn()
    getUserModelCenters.mockResolvedValue([
      { id: 2, code: 'center-a', name: 'Center A' },
    ])
    const { result } = renderHook(
      () =>
        usePlaygroundCenters({
          model: 'gpt-4o',
          center: 'center-removed',
          updateConfig,
        }),
      { wrapper }
    )
    await waitFor(() => expect(result.current.centers).toHaveLength(1))
    expect(result.current.showCenterSelector).toBe(true)
    expect(updateConfig).toHaveBeenCalledWith('center', '')
    expect(getUserModelCenters).toHaveBeenCalledWith('gpt-4o')
  })

  it('hides the center selector on tenant paths and clears any center value', async () => {
    window.__TENANT_CODE__ = 'acme'
    const updateConfig = vi.fn()
    const { result } = renderHook(
      () =>
        usePlaygroundCenters({
          model: 'gpt-4o',
          center: 'center-a',
          updateConfig,
        }),
      { wrapper }
    )
    expect(result.current.showCenterSelector).toBe(false)
    expect(result.current.centers).toEqual([])
    expect(getUserModelCenters).not.toHaveBeenCalled()
    await waitFor(() => expect(updateConfig).toHaveBeenCalledWith('center', ''))
  })
})
