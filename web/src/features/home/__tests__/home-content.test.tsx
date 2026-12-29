import { render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import { Home } from '../index'

const tenantCodeMock = vi.fn()
const useHomePageContentMock = vi.fn()

vi.mock('@/components/layout', () => ({
  PublicLayout: (props: { children: ReactNode }) => (
    <div data-testid='public-layout'>{props.children}</div>
  ),
}))

vi.mock('@/components/layout/components/footer', () => ({
  Footer: () => null,
}))

vi.mock('@/components/rich-content', () => ({
  RichContent: (props: {
    mode?: string
    tenantSafe?: boolean
    content: string
  }) => (
    <div
      data-testid='rich-content'
      data-mode={props.mode}
      data-tenant-safe={String(Boolean(props.tenantSafe))}
    >
      {props.content}
    </div>
  ),
}))

vi.mock('@/context/theme-provider', () => ({
  useTheme: () => ({ resolvedTheme: 'light' }),
}))

vi.mock('@/lib/tenant-path', () => ({
  tenantCode: () => tenantCodeMock(),
}))

vi.mock('@/stores/auth-store', () => ({
  useAuthStore: () => ({ auth: { user: null } }),
}))

vi.mock('../components', () => ({
  CTA: () => null,
  Features: () => null,
  Hero: () => null,
  HowItWorks: () => null,
  Stats: () => null,
}))

vi.mock('../hooks', () => ({
  useHomePageContent: () => useHomePageContentMock(),
}))

beforeEach(() => {
  tenantCodeMock.mockReset()
  useHomePageContentMock.mockReset()
})

describe('Home content rendering', () => {
  it('renders platform HTML content as isolated HTML', () => {
    tenantCodeMock.mockReturnValue('')
    useHomePageContentMock.mockReturnValue({
      content: '<section><h1>Platform home</h1></section>',
      isLoaded: true,
      isUrl: false,
    })
    render(<Home />)
    const content = screen.getByTestId('rich-content')
    expect(content).toHaveAttribute('data-mode', 'html')
    expect(content).toHaveAttribute('data-tenant-safe', 'false')
  })

  it('keeps platform external URL content in an iframe', () => {
    tenantCodeMock.mockReturnValue('')
    useHomePageContentMock.mockReturnValue({
      content: 'https://video.example/embed',
      isLoaded: true,
      isUrl: true,
    })
    render(<Home />)
    expect(screen.getByTitle('Custom Home Page')).toHaveAttribute(
      'src',
      'https://video.example/embed'
    )
  })

  it('renders tenant content as tenant-safe Markdown', () => {
    tenantCodeMock.mockReturnValue('acme')
    useHomePageContentMock.mockReturnValue({
      content: '# Tenant home\n<script>alert(1)</script>',
      isLoaded: true,
      isUrl: false,
    })
    render(<Home />)
    const content = screen.getByTestId('rich-content')
    expect(content).toHaveAttribute('data-mode', 'markdown')
    expect(content).toHaveAttribute('data-tenant-safe', 'true')
  })
})
