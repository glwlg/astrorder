import { lazy, Suspense, useEffect, useState } from 'react'
import { usePluginSettingsStore } from '../plugins/pluginSettingsStore'
import { hasExplicitAppProfile, setAppProfile } from './appProfile'
import { OPEN_ONBOARDING_WIZARD_EVENT, openOnboardingWizard } from './onboardingEvents'
import type { OnboardingWizardProps } from './OnboardingWizard'

export { OPEN_ONBOARDING_WIZARD_EVENT, openOnboardingWizard }
export type { OnboardingWizardProps as FirstLaunchProfileModalProps }

const LazyOnboardingWizard = lazy(() =>
  import('./OnboardingWizard').then((m) => ({ default: m.OnboardingWizard })),
)

export function FirstLaunchProfileModal(props: OnboardingWizardProps) {
  const hydrated = usePluginSettingsStore((s) => s.hydrated)
  const [mountMode, setMountMode] = useState<'none' | 'auto' | 'event'>(
    props.forceOpen || props.initialOpen ? 'event' : 'none',
  )

  useEffect(() => {
    if (props.forceOpen) {
      setMountMode('event')
      return
    }
    if (!hydrated || !props.ready) return
    if (hasExplicitAppProfile()) return
    if (props.hasExistingData) {
      // Existing local environments silently remain in developer mode without loading the wizard chunk.
      setAppProfile('developer')
      return
    }
    if (import.meta.env.MODE === 'test') return
    setMountMode((prev) => (prev === 'none' ? 'auto' : prev))
  }, [hydrated, props.forceOpen, props.hasExistingData, props.ready])

  useEffect(() => {
    const onOpen = () => setMountMode('event')
    window.addEventListener(OPEN_ONBOARDING_WIZARD_EVENT, onOpen)
    return () => window.removeEventListener(OPEN_ONBOARDING_WIZARD_EVENT, onOpen)
  }, [])

  if (mountMode === 'none') return null
  return (
    <Suspense fallback={null}>
      <LazyOnboardingWizard
        {...props}
        initialOpen={props.initialOpen || mountMode === 'event'}
      />
    </Suspense>
  )
}
