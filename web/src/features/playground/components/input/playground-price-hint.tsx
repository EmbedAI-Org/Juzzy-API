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
import { useTranslation } from 'react-i18next'

import {
  formatBillingCurrencyFromUSD,
  formatQuotaWithCurrency,
} from '@/lib/currency'

import { usePlaygroundPricing } from '../../hooks/use-playground-pricing'
import type { ComputeCenterOption } from '../../types'

function formatCNYPrice(value: number): string {
  return formatBillingCurrencyFromUSD(value, {
    digitsLarge: 4,
    digitsSmall: 6,
    abbreviate: false,
  })
}

export function PlaygroundPriceHint(props: {
  model: string
  group: string
  centers: ComputeCenterOption[]
  centerValue: string
}) {
  const { t } = useTranslation()
  const hint = usePlaygroundPricing({
    modelName: props.model,
    group: props.group,
    centers: props.centers,
    centerValue: props.centerValue,
  })

  if (!hint) return null

  return (
    <div
      className='text-muted-foreground flex flex-wrap items-center gap-x-3 gap-y-1 px-2 text-xs'
      data-testid='playground-price-hint'
    >
      {hint.requestPrice !== undefined && (
        <span>
          {t('Price')}: {formatCNYPrice(hint.requestPrice)} / {t('request')}
        </span>
      )}
      {hint.inputPrice !== undefined && (
        <span>
          {t('Input price')}: {formatCNYPrice(hint.inputPrice)} /{' '}
          {t('1M token')}
        </span>
      )}
      {hint.outputPrice !== undefined && (
        <span>
          {t('Output price')}: {formatCNYPrice(hint.outputPrice)} /{' '}
          {t('1M token')}
        </span>
      )}
      {hint.expression && (
        <span title={hint.expression}>
          {t('Billing expression')}: {hint.expression}
        </span>
      )}
      {hint.balanceQuota !== undefined && (
        <span>
          {t('Balance')}:{' '}
          {formatQuotaWithCurrency(hint.balanceQuota, {
            digitsLarge: 2,
            digitsSmall: 4,
            abbreviate: false,
          })}
        </span>
      )}
      <span>
        {t('Estimated only; final charge depends on actual usage')}
      </span>
    </div>
  )
}
