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
import { zodResolver } from '@hookform/resolvers/zod'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { ShieldCheck } from 'lucide-react'
import { useState } from 'react'
import { useForm, useWatch } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { LanguageSwitcher } from '@/components/language-switcher'
import { PasswordInput } from '@/components/password-input'
import {
  PasswordConfirmationStatus,
  PasswordStrength,
} from '@/components/password-strength'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { TwoFASetupDialog } from '@/features/security/components/dialogs/two-fa-setup-dialog'
import { handleServerError } from '@/lib/handle-server-error'
import { accountPasswordSchema } from '@/lib/password-policy'

import {
  activateRootBootstrap,
  claimRootBootstrap,
  enrollRootBootstrap,
  type RootBootstrapEnrollmentData,
} from './api'

const claimSchema = z.object({
  token: z.string().trim().min(1, 'Enter the one-time root activation token'),
})
const credentialsSchema = z
  .object({
    password: accountPasswordSchema,
    confirmPassword: z.string(),
  })
  .refine((values) => values.password === values.confirmPassword, {
    path: ['confirmPassword'],
    message: 'Passwords do not match',
})

type ClaimValues = z.infer<typeof claimSchema>
type CredentialValues = z.infer<typeof credentialsSchema>

export function RootActivationWizard() {
  const { t } = useTranslation()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [phase, setPhase] = useState<'claim' | 'credentials' | 'verify'>('claim')
  const [csrfToken, setCSRFToken] = useState('')
  const [enrollment, setEnrollment] =
    useState<RootBootstrapEnrollmentData | null>(null)
  const [showMFA, setShowMFA] = useState(false)

  const claimForm = useForm<ClaimValues>({
    resolver: zodResolver(claimSchema),
    defaultValues: { token: '' },
  })
  const credentialsForm = useForm<CredentialValues>({
    resolver: zodResolver(credentialsSchema),
    defaultValues: { password: '', confirmPassword: '' },
  })
  const password = useWatch({
    control: credentialsForm.control,
    name: 'password',
  })
  const confirmation = useWatch({
    control: credentialsForm.control,
    name: 'confirmPassword',
  })

  const claimMutation = useMutation({
    mutationFn: async (values: ClaimValues) => {
      const response = await claimRootBootstrap(values.token)
      if (!response.success || !response.data) {
        throw new Error(response.message || 'Root activation is invalid or expired.')
      }
      return response.data
    },
    onSuccess: (data) => {
      setCSRFToken(data.csrf_token)
      setPhase('credentials')
      claimForm.reset()
      claimMutation.reset()
    },
    onError: (error) => {
      handleServerError(error, t('Root activation is invalid or expired.'))
    },
  })

  const enrollMutation = useMutation({
    mutationFn: async (values: CredentialValues) => {
      const response = await enrollRootBootstrap(csrfToken, values.password)
      if (!response.success || !response.data) {
        throw new Error(response.message || 'Root activation is invalid or expired.')
      }
      return response.data
    },
    onSuccess: (data) => {
      setEnrollment(data)
      setPhase('verify')
      setShowMFA(true)
      credentialsForm.reset()
      enrollMutation.reset()
    },
    onError: (error) => {
      handleServerError(error, t('Failed to prepare root credentials'))
    },
  })

  const activateMutation = useMutation({
    mutationFn: async (code: string) => {
      if (!enrollment) throw new Error('Root activation is invalid or expired.')
      const response = await activateRootBootstrap(
        csrfToken,
        enrollment.flow_token,
        code
      )
      if (!response.success) {
        throw new Error(response.message || 'Root activation is invalid or expired.')
      }
    },
    onSuccess: () => {
      setShowMFA(false)
      setEnrollment(null)
      setCSRFToken('')
      claimForm.reset()
      credentialsForm.reset()
      claimMutation.reset()
      enrollMutation.reset()
      activateMutation.reset()
      queryClient.clear()
      toast.success(t('Root activation completed. Sign in with your new credentials.'))
      void navigate({ to: '/sign-in', replace: true })
    },
    onError: (error) => {
      handleServerError(error, t('Root activation is invalid or expired.'))
    },
  })

  return (
    <div className='bg-muted/40 relative min-h-svh py-10'>
      <div className='absolute top-4 right-4 sm:top-6 sm:right-6'>
        <LanguageSwitcher />
      </div>
      <main className='container mx-auto flex max-w-2xl flex-col gap-6 px-4'>
        <div className='space-y-2 text-center'>
          <h1 className='text-2xl font-semibold tracking-tight'>
            {t('Activate the root administrator')}
          </h1>
          <p className='text-muted-foreground text-sm'>
            {t('Use the operator-provided token, choose a new password, and enroll an authenticator.')}
          </p>
        </div>
        <Card className='shadow-lg'>
          <CardHeader>
            <CardTitle>{t('Secure initial activation')}</CardTitle>
            <CardDescription>
              {t('No default password is available. Activation data is kept only in this page and is never added to the URL.')}
            </CardDescription>
          </CardHeader>
          <CardContent>
            {phase === 'claim' && (
              <Form {...claimForm}>
                <form
                  className='space-y-4'
                  onSubmit={claimForm.handleSubmit((values) =>
                    claimMutation.mutate(values)
                  )}
                >
                  <Alert>
                    <ShieldCheck />
                    <AlertDescription>
                      {t('Paste the token exactly as received through the controlled operator channel. It expires shortly and can be claimed only once.')}
                    </AlertDescription>
                  </Alert>
                  <FormField
                    control={claimForm.control}
                    name='token'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('One-time activation token')}</FormLabel>
                        <FormControl>
                          <Input
                            {...field}
                            type='password'
                            autoComplete='off'
                            spellCheck={false}
                            disabled={claimMutation.isPending}
                          />
                        </FormControl>
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <Button
                    type='submit'
                    className='w-full'
                    disabled={claimMutation.isPending}
                  >
                    {claimMutation.isPending
                      ? t('Validating token…')
                      : t('Continue to credentials')}
                  </Button>
                </form>
              </Form>
            )}

            {phase === 'credentials' && (
              <Form {...credentialsForm}>
                <form
                  className='space-y-4'
                  onSubmit={credentialsForm.handleSubmit((values) =>
                    enrollMutation.mutate(values)
                  )}
                >
                  <FormField
                    control={credentialsForm.control}
                    name='password'
                    render={({ field }) => (
                      <FormItem>
                        <FormLabel>{t('New root password')}</FormLabel>
                        <FormControl describedBy='root-activation-password-strength'>
                          <PasswordInput
                            {...field}
                            autoComplete='new-password'
                            disabled={enrollMutation.isPending}
                          />
                        </FormControl>
                        <PasswordStrength
                          id='root-activation-password-strength'
                          value={password}
                        />
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <FormField
                    control={credentialsForm.control}
                    name='confirmPassword'
                    render={({ field, fieldState }) => (
                      <FormItem>
                        <FormLabel>{t('Confirm password')}</FormLabel>
                        <FormControl describedBy='root-activation-password-confirmation'>
                          <PasswordInput
                            {...field}
                            autoComplete='new-password'
                            disabled={enrollMutation.isPending}
                          />
                        </FormControl>
                        <PasswordConfirmationStatus
                          id='root-activation-password-confirmation'
                          password={password}
                          confirmation={confirmation}
                          hasFieldError={Boolean(fieldState.error)}
                        />
                        <FormMessage />
                      </FormItem>
                    )}
                  />
                  <Button
                    type='submit'
                    className='w-full'
                    disabled={enrollMutation.isPending}
                  >
                    {enrollMutation.isPending
                      ? t('Preparing authenticator…')
                      : t('Set password and enroll authenticator')}
                  </Button>
                </form>
              </Form>
            )}

            {phase === 'verify' && (
              <div className='space-y-4'>
                <Alert>
                  <ShieldCheck />
                  <AlertDescription>
                    {t('The account remains disabled until the authenticator code is verified. Save the backup codes before completing activation.')}
                  </AlertDescription>
                </Alert>
                {!showMFA && (
                  <Button className='w-full' onClick={() => setShowMFA(true)}>
                    {t('Resume authenticator setup')}
                  </Button>
                )}
              </div>
            )}
          </CardContent>
        </Card>
      </main>
      <TwoFASetupDialog
        open={phase === 'verify' && showMFA}
        setupData={enrollment}
        loading={activateMutation.isPending}
        initializing={false}
        onCancel={() => setShowMFA(false)}
        onEnable={async (code) => {
          await activateMutation.mutateAsync(code)
        }}
      />
    </div>
  )
}
