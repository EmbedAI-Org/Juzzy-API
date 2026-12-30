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

const i18n = createInstance()

beforeEach(async () => {
  localStorage.clear()
  delete window.__TENANT_CODE__
  useAuthStore.getState().auth.reset()
  await i18n.use(initReactI18next).init({
    lng: 'en',
    nsSeparator: false,
    resources: {
      en: {
        translation: {
          'Local playground session: real sending is enabled in a later phase':
            'Local session placeholder',
        },
      },
    },
  })
})

afterEach(() => {
  cleanup()
  localStorage.clear()
  useAuthStore.getState().auth.reset()
  delete window.__TENANT_CODE__
  vi.restoreAllMocks()
})

function emptyAssistantPlaceholder(): string {
  return 'Local session placeholder'
}

function LocalSessionHarness() {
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
      <button type='button' onClick={() => state.updateConfig('model', 'gpt-4o')}>
        set-model
      </button>
      <button
        type='button'
        onClick={() => conversation.handleSendMessage('hello local')}
      >
        send
      </button>
      <button type='button' onClick={state.clearMessages}>
        clear
      </button>
      <span data-testid='count'>{state.messages.length}</span>
      <span data-testid='generating'>{String(isGenerating)}</span>
      <span data-testid='conversation'>{state.conversationId}</span>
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

it('keeps playground sending local and persists conversation id, messages and model snapshot', async () => {
  useAuthStore.getState().auth.setUser({ id: 7, username: 'A', role: 1 })
  window.__TENANT_CODE__ = 'acme'
  const postSpy = vi.spyOn(api, 'post')

  render(
    <I18nextProvider i18n={i18n}>
      <LocalSessionHarness />
    </I18nextProvider>
  )

  await waitFor(() => expect(screen.getByTestId('count')).toHaveTextContent('0'))
  const initialSession = readSession()
  expect(initialSession?.key).toContain('acme')
  expect(initialSession?.key).toContain(':7:v1')
  expect(initialSession?.data.conversation_id).toBeTruthy()

  await act(async () => {
    screen.getByRole('button', { name: 'set-model' }).click()
  })
  await act(async () => {
    screen.getByRole('button', { name: 'send' }).click()
  })

  await waitFor(() =>
    expect(screen.getByTestId('count')).toHaveTextContent('2')
  )
  expect(postSpy).not.toHaveBeenCalled()
  expect(screen.getByTestId('generating')).toHaveTextContent('false')

  await waitFor(() => {
    const messagesKey = Object.keys(localStorage).find((item) =>
      item.includes('playground_messages')
    )
    expect(messagesKey).toBeTruthy()
    const stored = localStorage.getItem(messagesKey ?? '') ?? ''
    expect(stored).toContain('hello local')
    expect(stored).toContain(emptyAssistantPlaceholder())
  })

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
})
