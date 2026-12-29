type ActiveRecordingCheck = () => boolean

const registeredChecks = new Map<string, ActiveRecordingCheck>()
const activeLocks = new Set<symbol>()

/**
 * Registers a live predicate (e.g. a Zustand store selector) that reports
 * whether a recording or recording-finalization workflow is currently active.
 */
export function registerActiveRecordingCheck(id: string, check: ActiveRecordingCheck): () => void {
  registeredChecks.set(id, check)
  return () => {
    if (registeredChecks.get(id) === check) {
      registeredChecks.delete(id)
    }
  }
}

/**
 * Acquires a ref-counted lock marking that an active audio recording is in
 * progress (used by component/hook-scoped recorders such as chat voice input
 * and mobile live voice/duplex capture). Returns an idempotent release callback.
 */
export function acquireRecordingLock(label = 'recording'): () => void {
  const token = Symbol(label)
  activeLocks.add(token)
  let released = false
  return () => {
    if (released) return
    released = true
    activeLocks.delete(token)
  }
}

/**
 * Returns true if any audio recording (meeting recording, voice input, BLE
 * remote voice, or live voice/duplex session) is currently in progress.
 */
export function hasActiveRecording(): boolean {
  if (activeLocks.size > 0) return true
  for (const check of registeredChecks.values()) {
    try {
      if (check()) return true
    } catch {
      // Ignore individual predicate errors so other guards still evaluate.
    }
  }
  return false
}

export function clearActiveRecordingLocksForTests(): void {
  activeLocks.clear()
}
