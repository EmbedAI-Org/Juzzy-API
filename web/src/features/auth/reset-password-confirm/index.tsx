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
import { useNavigate } from '@tanstack/react-router'
import { CheckCircle2Icon } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { useCountdown } from '@/hooks/use-countdown'
import { api } from '@/lib/api'
import { handleServerError } from '@/lib/handle-server-error'
import { accountPasswordSchema } from '@/lib/password-policy'
import { AuthOperationError } from '@/lib/secure-verification'
import { createServerError } from '@/lib/server-error-message'

import { AuthLayout } from '../auth-layout'

export type ResetPasswordSearchParams = {
  email?: string
  token?: string
}

type ResetPasswordConfirmProps = ResetPasswordSearchParams

export function ResetPasswordConfirm({
  email,
  token,
}: ResetPasswordConfirmProps) {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const [password, setPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [loading, setLoading] = useState(false)
  const [completed, setCompleted] = useState(false)
  const {
    secondsLeft,
    isActive,
    start: startCountdown,
  } = useCountdown({ initialSeconds: 30 })

  const isValidResetLink = Boolean(email && token)

  async function handleSubmit() {
    if (!isValidResetLink || !email || !token) {
      toast.error(t('Invalid reset link, please request a new password reset'))
      return
    }

    if (!accountPasswordSchema.safeParse(password).success) {
      toast.error(t('Password must contain between 8 and 128 characters.'))
      return
    }

    if (password !== confirmPassword) {
      toast.error(t("Passwords don't match."))
      return
    }

    startCountdown()
    setLoading(true)
    try {
      const res = await api.post(
        '/api/user/reset',
        { email, token, password },
        {
          skipBusinessError: true,
        } as Record<string, unknown>
      )

      if (res?.data?.success) {
        setCompleted(true)
        toast.success(t('auth.resetPasswordConfirm.success'))
      } else {
        handleServerError(createServerError(res.data, t('Request failed')))
      }
    } catch (error) {
      handleServerError(AuthOperationError.from(error))
    } finally {
      setLoading(false)
    }
  }

  return (
    <AuthLayout>
      <div className='w-full space-y-8'>
        <div className='space-y-2'>
          <h2 className='text-center text-2xl font-semibold tracking-tight sm:text-left'>
            {t('Reset password')}
          </h2>
          <p className='text-muted-foreground text-left text-sm sm:text-base'>
            {completed
              ? t('auth.resetPasswordConfirm.success')
              : t('auth.resetPasswordConfirm.description')}
          </p>
        </div>

        <div className='space-y-4'>
          {!isValidResetLink && (
            <Alert variant='destructive'>
              <AlertDescription>
                {t('Invalid reset link, please request a new password reset.')}
              </AlertDescription>
            </Alert>
          )}

          <div className='space-y-2'>
            <Label htmlFor='email'>{t('Email')}</Label>
            <Input
              id='email'
              type='email'
              value={email || ''}
              disabled
              placeholder={t('Waiting for email...')}
            />
          </div>

          {completed ? (
            <div className='space-y-4'>
              <div className='text-primary flex items-center gap-2 text-sm'>
                <CheckCircle2Icon className='h-4 w-4' />
                <span>{t('auth.resetPasswordConfirm.success')}</span>
              </div>
              <Button
                className='w-full'
                onClick={() => navigate({ to: '/sign-in', replace: true })}
              >
                {t('auth.resetPasswordConfirm.backToLogin')}
              </Button>
            </div>
          ) : (
            <>
              <div className='space-y-2'>
                <Label htmlFor='password'>{t('New password')}</Label>
                <Input
                  id='password'
                  type='password'
                  autoComplete='new-password'
                  value={password}
                  onChange={(event) => setPassword(event.target.value)}
                  disabled={loading || !isValidResetLink}
                />
              </div>

              <div className='space-y-2'>
                <Label htmlFor='confirm-password'>
                  {t('Confirm password')}
                </Label>
                <Input
                  id='confirm-password'
                  type='password'
                  autoComplete='new-password'
                  value={confirmPassword}
                  onChange={(event) => setConfirmPassword(event.target.value)}
                  disabled={loading || !isValidResetLink}
                />
              </div>

              <Button
                className='w-full'
                onClick={handleSubmit}
                disabled={loading || isActive || !isValidResetLink}
              >
                {isActive
                  ? t('auth.resetPasswordConfirm.retry', {
                      seconds: secondsLeft,
                    })
                  : t('auth.resetPasswordConfirm.confirm')}
              </Button>

              <Button
                variant='link'
                className='w-full'
                onClick={() => navigate({ to: '/sign-in', replace: true })}
              >
                {t('Back to login')}
              </Button>
            </>
          )}
        </div>
      </div>
    </AuthLayout>
  )
}
