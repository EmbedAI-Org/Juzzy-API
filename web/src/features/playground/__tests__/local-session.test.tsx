import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import {
  useChatHandler,
  usePlaygroundConversation,
  usePlaygroundState,
} from '../hooks'
import { getMessageContent } from '../lib'

const i18n = createInstance()

beforeEach(async () => {
  localStorage.clear()
  delete window.__TENANT_CODE__
  useAuthStore.getState().auth.reset()
  await i18n.use(initReactI18next).init({
    lng: 'en',
    nsSeparator: false,
    resources: { en: { translation: {} } },
  })
})

afterEach(() => {
  cleanup()
  localStorage.clear()
  useAuthStore.getState().auth.reset()
  delete window.__TENANT_CODE__
  vi.restoreAllMocks()
})

function SessionHarness() {
  const state = usePlaygroundState()
  const { sendChat, isGenerating } = useChatHandler({
    config: state.config,
    parameterEnabled: state.parameterEnabled,
    onMessageUpdate: state.updateMessages,
  })
  const conversation = usePlaygroundConversation({
    messages: state.messages,
    updateMessages: state.updateMessages,
    sendChat,
  })

  return (
    <div>
      <button
        type='button'
        onClick={() => state.updateConfig('stream', false)}
      >
        disable-stream
      </button>
      <button
        type='button'
        onClick={() => state.updateConfig('center', 'center-a')}
      >
        set-center
      </button>
      <button
        type='button'
        onClick={() => conversation.handleSendMessage('hello real')}
      >
        send
      </button>
      <button type='button' onClick={state.clearMessages}>
        clear
      </button>
      <span data-testid='count'>{state.messages.length}</span>
      <span data-testid='generating'>{String(isGenerating)}</span>
      <span data-testid='conversation'>{state.conversationId}</span>
      <span data-testid='content'>
        {state.messages.map((message) => getMessageContent(message)).join('|')}
      </span>
    </div>
  )
}

function readSession() {
  const key = Object.keys(localStorage).find((item) =>
    item.includes('playground_session')
  )
  if (!key) return null
  const raw = JSON.parse(localStorage.getItem(key) ?? '{}') as {
    data?: { conversation_id?: string; model_snapshot?: { model?: string } }
  }
  return { key, data: raw.data ?? {} }
}

it('sends a real chat completion request and persists local session state', async () => {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'A', role: 1 })
  window.__TENANT_CODE__ = 'acme'
  const postSpy = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      id: 'chatcmpl-test',
      object: 'chat.completion',
      choices: [
        {
          index: 0,
          message: { role: 'assistant', content: 'pong from upstream' },
          finish_reason: 'stop',
        },
      ],
    },
  } as never)
  const { unmount } = render(
    <I18nextProvider i18n={i18n}>
      <SessionHarness />
    </I18nextProvider>
  )

  await waitFor(() => expect(screen.getByTestId('count')).toHaveTextContent('0'))
  const initialSession = readSession()
  expect(initialSession?.key).toContain('acme')
  expect(initialSession?.key).toContain(':7:v1')
  expect(initialSession?.data.conversation_id).toBeTruthy()

  await act(async () => {
    screen.getByRole('button', { name: 'disable-stream' }).click()
  })
  await act(async () => {
    screen.getByRole('button', { name: 'send' }).click()
  })

  await waitFor(() =>
    expect(screen.getByTestId('count')).toHaveTextContent('2')
  )
  expect(postSpy).toHaveBeenCalledTimes(1)
  expect(postSpy.mock.calls[0][0]).toBe('/pg/chat/completions')
  expect(
    (postSpy.mock.calls[0][2] as { headers?: Record<string, string> } | undefined)
      ?.headers
  ).toBeUndefined()
  await waitFor(() =>
    expect(screen.getByTestId('content')).toHaveTextContent(
      'hello real|pong from upstream'
    )
  )
  expect(screen.getByTestId('generating')).toHaveTextContent('false')

  await waitFor(() => {
    const stored = Object.keys(localStorage)
      .filter((item) => item.includes('playground_messages'))
      .map((key) => localStorage.getItem(key) ?? '')
      .join('')
    expect(stored).toContain('hello real')
    expect(stored).toContain('pong from upstream')
  }, { timeout: 3000 })

  const session = readSession()
  expect(session?.data.model_snapshot?.model).toBe('gpt-4o')

  const firstConversationId = screen.getByTestId('conversation').textContent
  await act(async () => {
    screen.getByRole('button', { name: 'clear' }).click()
  })
  await waitFor(() =>
    expect(screen.getByTestId('conversation').textContent).not.toBe(
      firstConversationId
    )
  )
  expect(readSession()?.data.conversation_id).not.toBe(firstConversationId)

  // Reloading the page restores local messages without re-sending.
  unmount()
  render(
    <I18nextProvider i18n={i18n}>
      <SessionHarness />
    </I18nextProvider>
  )
  await waitFor(() => expect(screen.getByTestId('count')).toHaveTextContent('0'))
  expect(postSpy).toHaveBeenCalledTimes(1)
})

it('sends the selected compute center and persists the operation id', async () => {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'A', role: 1 })
  window.__TENANT_CODE__ = 'acme'
  const postSpy = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      id: 'chatcmpl-center',
      object: 'chat.completion',
      choices: [
        {
          index: 0,
          message: { role: 'assistant', content: 'center reply' },
          finish_reason: 'stop',
        },
      ],
    },
    headers: { 'x-operation-id': 'op-center-1' },
  } as never)

  render(
    <I18nextProvider i18n={i18n}>
      <SessionHarness />
    </I18nextProvider>
  )

  await waitFor(() => expect(screen.getByTestId('count')).toHaveTextContent('0'))
  await act(async () => {
    screen.getByRole('button', { name: 'disable-stream' }).click()
  })
  await act(async () => {
    screen.getByRole('button', { name: 'set-center' }).click()
  })
  await act(async () => {
    screen.getByRole('button', { name: 'send' }).click()
  })

  await waitFor(() =>
    expect(screen.getByTestId('content')).toHaveTextContent(
      'hello real|center reply'
    )
  )
  expect(
    (postSpy.mock.calls[0][2] as { headers?: Record<string, string> } | undefined)
      ?.headers
  ).toEqual({ 'X-Compute-Center': 'center-a' })

  await waitFor(() => {
    const stored = Object.keys(localStorage)
      .filter((item) => item.includes('playground_messages'))
      .map((key) => localStorage.getItem(key) ?? '')
      .join('')
    expect(stored).toContain('op-center-1')
  }, { timeout: 3000 })
})
