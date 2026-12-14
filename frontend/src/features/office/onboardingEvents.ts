export const OPEN_ONBOARDING_WIZARD_EVENT = 'astrorder:open-onboarding-wizard'

export function openOnboardingWizard(): void {
  if (typeof window === 'undefined') return
  window.dispatchEvent(new CustomEvent(OPEN_ONBOARDING_WIZARD_EVENT))
}
