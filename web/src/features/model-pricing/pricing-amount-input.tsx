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
import { useId, useState, type ComponentProps } from 'react'
import { useTranslation } from 'react-i18next'

import { Input } from '@/components/ui/input'
import { InputGroupInput } from '@/components/ui/input-group'
import { formatPricingNumber } from '@/features/system-settings/models/pricing-format'

import type { PricingCurrency } from './currency'

type PricingAmountInputProps = Omit<
  ComponentProps<'input'>,
  'value' | 'onChange' | 'type'
> & {
  value: string | number
  onChange: (amount: string) => void
  currency?: PricingCurrency
  grouped?: boolean
}

/** The parent owns the CNY amount; this input owns the uncommitted text. */
export function PricingAmountInput({
  value,
  onChange,
  grouped,
  ...props
}: PricingAmountInputProps) {
  const { t } = useTranslation()
  const errorId = useId()
  const source = String(value)
  const [draft, setDraft] = useState<{
    text: string
    source: string
  } | null>(null)
  let displayed = ''
  if (value !== '') {
    const amount = Number(value)
    if (Number.isFinite(amount)) {
      displayed = Number(formatPricingNumber(amount)).toLocaleString('en-US', {
        useGrouping: false,
        maximumFractionDigits: 12,
      })
    }
  }
  const text = draft?.source === source ? draft.text : displayed
  const amount = text === '' || text === '.' ? 0 : Number(text)
  const invalid = !Number.isFinite(amount) || amount < 0
  const error = invalid
    ? t('The price must be a finite, non-negative number.')
    : ''
  const Control = grouped ? InputGroupInput : Input

  return (
    <>
      <Control
        {...props}
        ref={(element) => {
          element?.setCustomValidity(error)
          if (typeof props.ref === 'function') return props.ref(element)
          if (props.ref) props.ref.current = element
        }}
        data-pricing-amount=''
        type='text'
        inputMode='decimal'
        value={text}
        aria-invalid={invalid || props['aria-invalid'] || undefined}
        aria-describedby={
          [props['aria-describedby'], invalid ? errorId : '']
            .filter(Boolean)
            .join(' ') || undefined
        }
        onChange={(event) => {
          const next = event.target.value
          if (!/^(\d+(\.\d*)?|\.\d*)?$/.test(next)) return
          const nextAmount = next === '.' || next === '' ? 0 : Number(next)
          if (!Number.isFinite(nextAmount)) {
            setDraft({ text: next, source })
            return
          }
          const canonical =
            next === '' || next === '.' ? '' : formatPricingNumber(nextAmount)
          const nextSource =
            typeof value === 'number' ? String(Number(canonical)) : canonical
          setDraft({ text: next, source: nextSource })
          if (nextSource !== source) onChange(canonical)
        }}
        onFocus={(event) => {
          props.onFocus?.(event)
          if (Number(event.currentTarget.value) === 0) {
            event.currentTarget.select()
          }
        }}
      />
      {invalid && (
        <span
          id={errorId}
          role='alert'
          data-pricing-error=''
          className={
            grouped
              ? 'text-destructive order-[10000] w-full px-2.5 pb-1 text-xs'
              : 'text-destructive block text-xs'
          }
        >
          {error}
        </span>
      )}
    </>
  )
}
