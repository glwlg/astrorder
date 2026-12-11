import { memo, useEffect, useMemo, useRef, useState, type CSSProperties } from 'react'
import './live2dMascotRig.css'

export type Live2DMascotState = 'working' | 'idle' | 'approval' | 'happy'
export type Live2DCharacterId = 'stella' | 'stella_classic' | 'kuro' | 'sora' | 'mochi'

export const ALL_LIVE2D_CHARACTER_IDS: readonly Live2DCharacterId[] = [
  'stella',
  'kuro',
  'sora',
  'mochi',
  'stella_classic',
]

export interface Live2DMascotRigProps {
  /** Which Live2D character spec to render (defaults to 'stella') */
  characterId?: Live2DCharacterId
  spriteState: Live2DMascotState
  /** Speech bubble line — changing this triggers natural independent mouth lip-sync chatter! */
  bubbleText?: string
  /** Stage pause flag (WCAG 2.2.2 Pause, Stop, Hide) — pauses autonomous ambient motion while still responding to direct user cursor input */
  paused?: boolean
  /** Incremented on poke / spin / land / treat to trigger an immediate spring secondary-bone impulse */
  impulseKey?: number
  /** 'full' for roaming playground figurine; 'bust' zooms cleanly on head & shoulders for compact avatars */
  framing?: 'full' | 'bust'
  className?: string
}

export interface Live2DCharacterLayers {
  legs: string
  skirt?: string
  jacket: string
  armLeft: string
  armRight: string
  backHair?: string
  backHairLeft?: string
  backHairRight?: string
  wingLeft?: string
  wingRight?: string
  tail?: string
  earLeft?: string
  earRight?: string
  antenna?: string
  headSclera: string
  eyesIris: string
  eyeMask: string
  eyesBlink: string
  eyesHappy: string
  eyesApproval: string
  mouthClosed: string
  vfxWorking: string
  vfxHappy: string
}

export interface Live2DCharacterPivots {
  neck: string
  waist: string
  skirt?: string
  jacket: string
  armL: string
  armR: string
  backHair?: string
  hairL?: string
  hairR?: string
  wingL?: string
  wingR?: string
  tail?: string
  earL?: string
  earR?: string
  antenna?: string
  bustOrigin: string
  bustY: string
  bustScale: string
}

export interface Live2DCharacterSpec {
  id: Live2DCharacterId
  label: string
  shortLabel: string
  /** Vertical ratio (0..1) of the eyes inside the character box for accurate cursor gaze targeting */
  eyeCenterYRatio: number
  /** Optional wing physics flavor ('angel' = wide graceful beats; 'messenger' = zippy courier flutter) */
  wingStyle?: 'angel' | 'messenger'
  /** Optional tail physics flavor ('cat' = sinuous feline swish; 'shiba' = upbeat wagging curl) */
  tailStyle?: 'cat' | 'shiba'
  layers: Live2DCharacterLayers
  pivots: Live2DCharacterPivots
}

function commonLayers(kind: Live2DCharacterId) {
  const base = `/studio-robots/${kind}`
  return {
    legs: `${base}/layer_legs.webp`,
    jacket: `${base}/layer_jacket.webp`,
    armLeft: `${base}/layer_arm_left.webp`,
    armRight: `${base}/layer_arm_right.webp`,
    headSclera: `${base}/layer_head_sclera.webp`,
    eyesIris: `${base}/layer_eyes_iris.webp`,
    eyeMask: `${base}/layer_eye_mask.webp`,
    eyesBlink: `${base}/layer_eyes_blink.webp`,
    eyesHappy: `${base}/layer_eyes_happy.webp`,
    eyesApproval: `${base}/layer_eyes_approval.webp`,
    mouthClosed: `${base}/layer_mouth_closed.webp`,
    vfxWorking: `${base}/layer_vfx_working.webp`,
    vfxHappy: `${base}/layer_vfx_happy.webp`,
  }
}

export const LIVE2D_CHARACTER_SPECS: Record<Live2DCharacterId, Live2DCharacterSpec> = {
  stella: {
    id: 'stella',
    label: '星序酱 · 天降翼',
    shortLabel: '天降翼',
    eyeCenterYRatio: 0.31,
    wingStyle: 'angel',
    layers: {
      ...commonLayers('stella'),
      backHair: '/studio-robots/stella/layer_back_hair.webp',
      wingLeft: '/studio-robots/stella/layer_wing_left.webp',
      wingRight: '/studio-robots/stella/layer_wing_right.webp',
    },
    pivots: {
      neck: '50% 38.5%',
      waist: '50% 58%',
      jacket: '50% 58%',
      armL: '42.9% 44.4%',
      armR: '57% 44.4%',
      backHair: '50% 36%',
      wingL: '39.5% 44.8%',
      wingR: '60.4% 44.8%',
      bustOrigin: '50% 25%',
      bustY: '25%',
      bustScale: '2.08',
    },
  },
  stella_classic: {
    id: 'stella_classic',
    label: '星序酱 · 暖白',
    shortLabel: '暖白',
    eyeCenterYRatio: 0.31,
    layers: {
      ...commonLayers('stella_classic'),
      skirt: '/studio-robots/stella_classic/layer_skirt.webp',
      backHairLeft: '/studio-robots/stella_classic/layer_back_hair_left.webp',
      backHairRight: '/studio-robots/stella_classic/layer_back_hair_right.webp',
      antenna: '/studio-robots/stella_classic/layer_antenna.webp',
    },
    pivots: {
      neck: '50% 38.7%',
      waist: '50% 57.5%',
      skirt: '50% 57.6%',
      jacket: '50% 57%',
      armL: '43.4% 44.6%',
      armR: '57.3% 44.7%',
      hairL: '37% 38.8%',
      hairR: '62.9% 38.8%',
      antenna: '67.3% 24.6%',
      bustOrigin: '50% 25%',
      bustY: '25%',
      bustScale: '2.08',
    },
  },
  kuro: {
    id: 'kuro',
    label: '小墨 · 极客猫娘',
    shortLabel: '小墨',
    eyeCenterYRatio: 0.31,
    tailStyle: 'cat',
    layers: {
      ...commonLayers('kuro'),
      skirt: '/studio-robots/kuro/layer_skirt.webp',
      tail: '/studio-robots/kuro/layer_tail.webp',
      earLeft: '/studio-robots/kuro/layer_ear_left.webp',
      earRight: '/studio-robots/kuro/layer_ear_right.webp',
    },
    pivots: {
      neck: '50% 38.6%',
      waist: '50% 57.8%',
      skirt: '50% 58%',
      jacket: '50% 57.2%',
      armL: '43.1% 44.8%',
      armR: '56.7% 44.8%',
      tail: '51.9% 60.7%',
      earL: '40.1% 13.3%',
      earR: '59.8% 13.3%',
      bustOrigin: '50% 24%',
      bustY: '26%',
      bustScale: '2.02',
    },
  },
  sora: {
    id: 'sora',
    label: '云雀 · 飞翼信使',
    shortLabel: '云雀',
    eyeCenterYRatio: 0.31,
    wingStyle: 'messenger',
    layers: {
      ...commonLayers('sora'),
      skirt: '/studio-robots/sora/layer_skirt.webp',
      wingLeft: '/studio-robots/sora/layer_wing_left.webp',
      wingRight: '/studio-robots/sora/layer_wing_right.webp',
    },
    pivots: {
      neck: '49.9% 39.9%',
      waist: '50% 58%',
      skirt: '50% 58.2%',
      jacket: '50% 57.5%',
      armL: '42.1% 44.7%',
      armR: '57.8% 44.7%',
      wingL: '40.8% 47.8%',
      wingR: '59.1% 47.8%',
      bustOrigin: '50% 25%',
      bustY: '25%',
      bustScale: '2.06',
    },
  },
  mochi: {
    id: 'mochi',
    label: '柴宝 · 工装柴犬',
    shortLabel: '柴宝',
    eyeCenterYRatio: 0.38,
    tailStyle: 'shiba',
    layers: {
      ...commonLayers('mochi'),
      tail: '/studio-robots/mochi/layer_tail.webp',
      earLeft: '/studio-robots/mochi/layer_ear_left.webp',
      earRight: '/studio-robots/mochi/layer_ear_right.webp',
    },
    pivots: {
      neck: '50% 50%',
      waist: '50% 68.5%',
      jacket: '50% 68%',
      armL: '39% 56.4%',
      armR: '60.9% 56.4%',
      tail: '64.1% 74.5%',
      earL: '38% 22.1%',
      earR: '61.9% 22%',
      bustOrigin: '50% 35%',
      bustY: '14%',
      bustScale: '1.72',
    },
  },
}

/** Collect all concrete organ layer URLs for preloading a given Live2D character */
export function getLive2DCharacterLayerUrls(characterId: Live2DCharacterId): string[] {
  const spec = LIVE2D_CHARACTER_SPECS[characterId]
  return Object.values(spec.layers).filter((v): v is string => typeof v === 'string' && v.length > 0)
}

// Singleton shared global pointer tracker so N Live2D rigs on screen share ONE passive listener
const sharedPointer = { x: 0, y: 0, activeAt: -10_000 }
let sharedPointerRefCount = 0

function handleSharedPointerMove(ev: PointerEvent | MouseEvent): void {
  sharedPointer.x = ev.clientX
  sharedPointer.y = ev.clientY
  sharedPointer.activeAt = performance.now()
}

function handleSharedPointerLeave(): void {
  sharedPointer.activeAt = -10_000
}

function acquireSharedPointer(): () => void {
  if (typeof window === 'undefined') return () => {}
  if (sharedPointerRefCount === 0) {
    window.addEventListener('pointermove', handleSharedPointerMove, { passive: true })
    window.addEventListener('mousemove', handleSharedPointerMove, { passive: true })
    window.addEventListener('blur', handleSharedPointerLeave)
    document.addEventListener('mouseleave', handleSharedPointerLeave)
  }
  sharedPointerRefCount += 1
  return () => {
    sharedPointerRefCount = Math.max(0, sharedPointerRefCount - 1)
    if (sharedPointerRefCount === 0) {
      window.removeEventListener('pointermove', handleSharedPointerMove)
      window.removeEventListener('mousemove', handleSharedPointerMove)
      window.removeEventListener('blur', handleSharedPointerLeave)
      document.removeEventListener('mouseleave', handleSharedPointerLeave)
    }
  }
}

interface SpringAxis {
  val: number
  vel: number
}

function stepSpring(axis: SpringAxis, target: number, stiffness: number, damping: number, dt: number): number {
  const force = (target - axis.val) * stiffness - axis.vel * damping
  axis.vel += force * dt
  axis.val += axis.vel * dt
  return axis.val
}

function clamp(v: number, min: number, max: number): number {
  return v < min ? min : v > max ? max : v
}

function prefersReducedMotion(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return false
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

/**
 * Multi-character articulated 60fps Live2D puppet rig (supports 5 characters with
 * character-specific secondary physics: angel/messenger wings, flowing hair curtains,
 * twin-tails, bouncing antennas, sinuous/wagging tails, and twitching animal ears).
 *
 * Performance architecture:
 * - Single shared passive pointer listener across all active Live2D characters
 * - Auto-suspends requestAnimationFrame when document.hidden === true (0% background CPU/GPU)
 * - Pure compositor-only transforms directly on DOM refs (zero React setState per frame)
 */
export const Live2DMascotRig = memo(function Live2DMascotRig({
  characterId = 'stella',
  spriteState,
  bubbleText = '',
  paused = false,
  impulseKey = 0,
  framing = 'full',
  className = '',
}: Live2DMascotRigProps) {
  const spec = LIVE2D_CHARACTER_SPECS[characterId] ?? LIVE2D_CHARACTER_SPECS.stella
  const specRef = useRef<Live2DCharacterSpec>(spec)
  specRef.current = spec

  const rootRef = useRef<HTMLDivElement | null>(null)
  const upperBodyRef = useRef<HTMLDivElement | null>(null)
  const skirtRef = useRef<HTMLImageElement | null>(null)
  const jacketRef = useRef<HTMLImageElement | null>(null)
  const backHairRef = useRef<HTMLImageElement | null>(null)
  const hairLRef = useRef<HTMLImageElement | null>(null)
  const hairRRef = useRef<HTMLImageElement | null>(null)
  const wingLRef = useRef<HTMLImageElement | null>(null)
  const wingRRef = useRef<HTMLImageElement | null>(null)
  const tailRef = useRef<HTMLImageElement | null>(null)
  const armLRef = useRef<HTMLImageElement | null>(null)
  const armRRef = useRef<HTMLImageElement | null>(null)
  const headRef = useRef<HTMLDivElement | null>(null)
  const antennaRef = useRef<HTMLImageElement | null>(null)
  const earLRef = useRef<HTMLImageElement | null>(null)
  const earRRef = useRef<HTMLImageElement | null>(null)
  const irisRef = useRef<HTMLImageElement | null>(null)
  const mouthClosedRef = useRef<HTMLImageElement | null>(null)
  const vfxWorkRef = useRef<HTMLImageElement | null>(null)
  const vfxHappyRef = useRef<HTMLImageElement | null>(null)

  const stateRef = useRef<Live2DMascotState>(spriteState)
  stateRef.current = spriteState
  const pausedRef = useRef<boolean>(paused)
  pausedRef.current = paused

  const [blinking, setBlinking] = useState(false)
  const [reducedMotion, setReducedMotion] = useState<boolean>(prefersReducedMotion)
  const reducedMotionRef = useRef<boolean>(reducedMotion)
  reducedMotionRef.current = reducedMotion

  const talkUntilRef = useRef<number>(0)

  const physicsRef = useRef({
    eyeX: { val: 0, vel: 0 },
    eyeY: { val: 0, vel: 0 },
    headYaw: { val: 0, vel: 0 },
    headPitch: { val: 0, vel: 0 },
    headRoll: { val: 0, vel: 0 },
    headX: { val: 0, vel: 0 },
    headY: { val: 0, vel: 0 },
    antenna: { val: 0, vel: 0 },
    backHair: { val: 0, vel: 0 },
    hairL: { val: 0, vel: 0 },
    hairR: { val: 0, vel: 0 },
    wingL: { val: 0, vel: 0 },
    wingR: { val: 0, vel: 0 },
    tail: { val: 0, vel: 0 },
    earL: { val: 0, vel: 0 },
    earR: { val: 0, vel: 0 },
    armL: { val: 0, vel: 0 },
    armR: { val: 0, vel: 0 },
    skirt: { val: 0, vel: 0 },
    prevHeadRoll: 0,
    prevHeadYaw: 0,
    nextEarTwitchAt: performance.now() + 1800 + Math.random() * 2600,
    earTwitchSide: 1 as 1 | -1,
    phaseOffset: Math.random() * Math.PI * 2,
  })

  useEffect(() => {
    if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    const onChange = () => setReducedMotion(mq.matches)
    onChange()
    if (typeof mq.addEventListener === 'function') {
      mq.addEventListener('change', onChange)
      return () => mq.removeEventListener('change', onChange)
    }
    return undefined
  }, [])

  useEffect(() => {
    if (!bubbleText || paused) return
    talkUntilRef.current = performance.now() + 1850
  }, [bubbleText, paused])

  useEffect(() => {
    if (impulseKey <= 0) return
    const p = physicsRef.current
    const gain = reducedMotionRef.current ? 0.72 : 1
    const dir = impulseKey % 2 === 0 ? 1 : -1
    p.headRoll.vel += dir * 95 * gain
    p.headYaw.vel += dir * 110 * gain
    p.antenna.vel -= dir * 320 * gain
    p.backHair.vel -= dir * 130 * gain
    p.hairL.vel -= dir * 185 * gain
    p.hairR.vel += dir * 185 * gain
    p.wingL.vel += 230 * gain
    p.wingR.vel += 230 * gain
    p.tail.vel += dir * 240 * gain
    p.earL.vel -= 220 * gain
    p.earR.vel += 220 * gain
    p.armL.vel += 180 * gain
    p.armR.vel -= 180 * gain
    p.skirt.vel += dir * 55 * gain
    talkUntilRef.current = performance.now() + 1500
  }, [impulseKey])

  // Natural single & occasional double auto-blink loop (pauses cleanly when hidden or paused)
  useEffect(() => {
    if (paused || spriteState === 'happy' || spriteState === 'approval') {
      setBlinking(false)
      return
    }
    let alive = true
    const timers: number[] = []
    const after = (ms: number, fn: () => void) => {
      const id = window.setTimeout(() => {
        if (alive) fn()
      }, ms)
      timers.push(id)
    }
    const scheduleNext = () => {
      const waitMs = (reducedMotion ? 3200 : 2300) + Math.random() * 2500
      after(waitMs, () => {
        if (typeof document !== 'undefined' && document.hidden) {
          scheduleNext()
          return
        }
        setBlinking(true)
        const closeMs = 120 + Math.random() * 40
        after(closeMs, () => {
          setBlinking(false)
          if (!reducedMotion && Math.random() < 0.26) {
            after(100, () => {
              setBlinking(true)
              after(115, () => {
                setBlinking(false)
                scheduleNext()
              })
            })
          } else {
            scheduleNext()
          }
        })
      })
    }
    scheduleNext()
    return () => {
      alive = false
      for (const id of timers) window.clearTimeout(id)
    }
  }, [paused, reducedMotion, spriteState])

  // Ref-counted singleton global pointer subscription
  useEffect(() => acquireSharedPointer(), [])

  // 60fps Live2D articulated multi-bone spring loop with automatic background visibility suspension
  useEffect(() => {
    let rafId = 0
    let lastTs = performance.now()
    let cachedRect: { cx: number; cy: number; at: number } = { cx: 0, cy: 0, at: -10_000 }
    let cachedAnchor: Element | null = null
    let cachedAnchorRoot: HTMLDivElement | null = null

    const stopLoop = () => {
      if (rafId) {
        window.cancelAnimationFrame(rafId)
        rafId = 0
      }
    }

    const tick = (now: number) => {
      if (typeof document !== 'undefined' && document.hidden) {
        rafId = 0
        return
      }

      const dt = Math.min(0.05, Math.max(0.004, (now - lastTs) / 1000))
      lastTs = now

      const root = rootRef.current
      if (!root) {
        rafId = window.requestAnimationFrame(tick)
        return
      }

      const p = physicsRef.current
      const curSpec = specRef.current
      const t = now / 1000 + p.phaseOffset
      const mode = stateRef.current
      const isPaused = pausedRef.current
      const motionGain = reducedMotionRef.current ? 0.78 : 1

      if (cachedAnchorRoot !== root) {
        cachedAnchorRoot = root
        cachedAnchor = root.closest('.acs-roam-anchor')
      }
      const isMoving = !isPaused && cachedAnchor?.getAttribute('data-moving') === 'true'
      const facingAttr = cachedAnchor?.getAttribute('data-facing')
      const walkDir = isMoving ? (facingAttr === 'left' ? -1 : 1) : 0

      const ptrAge = now - sharedPointer.activeAt
      const pointerActive = ptrAge < (isPaused ? 1400 : 5200)
      if (pointerActive && now - cachedRect.at > 250) {
        const rect = root.getBoundingClientRect()
        if (rect.width > 0 && rect.height > 0) {
          cachedRect = {
            cx: rect.left + rect.width * 0.5,
            cy: rect.top + rect.height * curSpec.eyeCenterYRatio,
            at: now,
          }
        }
      }

      const pointerFresh = pointerActive && cachedRect.at > 0
      let targetLookX = 0
      let targetLookY = 0
      let cursorProximity = 0

      if (pointerFresh) {
        const dx = sharedPointer.x - cachedRect.cx
        const dy = sharedPointer.y - cachedRect.cy
        const dist = Math.hypot(dx, dy)
        cursorProximity = clamp(1 - (dist - 80) / 240, 0, 1)
        const attention = mode === 'working' ? clamp(1.25 - dist / 850, 0.38, 1) : 1
        targetLookX = Math.tanh(dx / 200) * attention
        targetLookY = Math.tanh(dy / 180) * attention
      } else if (isPaused) {
        targetLookX = 0
        targetLookY = 0
      } else if (mode === 'working') {
        targetLookX = Math.sin(t * 1.8) * 0.65 * motionGain
        targetLookY = (0.55 + Math.sin(t * 3.6) * 0.14) * motionGain
      } else if (walkDir !== 0) {
        targetLookX = walkDir * 0.72 * motionGain
        targetLookY = -0.05
      } else {
        targetLookX = (Math.sin(t * 0.75) * 0.68 + Math.sin(t * 1.9) * 0.16) * motionGain
        targetLookY = Math.sin(t * 0.52 + 0.8) * 0.32 * motionGain
      }

      const eyeX = stepSpring(p.eyeX, targetLookX, 220, 21, dt)
      const eyeY = stepSpring(p.eyeY, targetLookY, 220, 21, dt)

      const ambient = isPaused ? 0 : motionGain
      const breath = Math.sin(t * 2.2) * ambient
      const nearHover = framing === 'full' && cursorProximity > 0.3

      let targetHeadYaw = eyeX * 22 * motionGain
      let targetHeadPitch = -eyeY * 13.5 * motionGain + breath * 2.0
      let targetHeadRoll = eyeX * 11 * motionGain + Math.sin(t * 1.35) * 4.2 * ambient
      let targetHeadX = eyeX * 1.95 * motionGain
      let targetHeadY = eyeY * 1.2 * motionGain + breath * 0.75

      let targetArmL = (5 + Math.sin(t * 2.2 + 0.4) * 11) * ambient
      let targetArmR = (-5 - Math.sin(t * 2.2 + 0.4) * 11) * ambient
      if (nearHover && mode === 'idle' && !isMoving) {
        const waveCycle = Math.sin(t * 9.5) * (isPaused ? 0 : 18 * motionGain)
        targetArmR = -48 * motionGain + waveCycle
        targetHeadRoll = (10 + Math.sin(t * 4.75) * 4.5 * ambient) * motionGain
      }

      let upperBodyY = breath * -1.1
      let upperBodyRot = eyeX * 3.6 * motionGain + walkDir * 3.8 + Math.sin(t * 1.1) * 1.4 * ambient
      let chestScaleY = 1 + breath * 0.026
      let targetSkirt = -upperBodyRot * 0.75 + Math.sin(t * 2.2 - 0.6) * 2.4 * ambient - walkDir * 5.2

      if (isMoving) {
        const stride = Math.sin(t * 10.5) * motionGain
        targetArmL = 8 + stride * 24
        targetArmR = -8 + stride * 24
        targetHeadRoll += stride * 4.5
        upperBodyY = -Math.abs(stride) * 1.6
        targetSkirt = -walkDir * 6.5 + stride * 4.5
      } else if (mode === 'working' && !isPaused) {
        const tapL = Math.sin(t * 13.5) * motionGain
        const tapR = Math.sin(t * 13.5 + Math.PI * 0.85) * motionGain
        targetArmL = 22 + tapL * 14
        targetArmR = -22 - tapR * 14
        targetHeadRoll = eyeX * 7 * motionGain + Math.sin(t * 6.75) * 4.4 * motionGain
        targetHeadPitch = -8 * motionGain + Math.sin(t * 6.75) * 3.5 * motionGain
        targetHeadY = 1.0 + Math.abs(Math.sin(t * 6.75)) * 0.9 * motionGain
        upperBodyY = Math.sin(t * 6.75) * -0.9 * motionGain
      } else if (mode === 'working' && isPaused) {
        targetArmL = 18
        targetArmR = -18
      } else if (mode === 'approval') {
        const wave = Math.sin(t * 8.4) * ambient
        targetArmL = 38 + wave * 16
        targetArmR = -38 - wave * 16
        targetHeadRoll = -5 + Math.sin(t * 4.2) * 8.5 * ambient + eyeX * 5 * motionGain
        targetHeadY = -1.0 * ambient + Math.sin(t * 8.4) * 0.8 * ambient
        upperBodyY = -Math.abs(Math.sin(t * 4.2)) * 2.4 * ambient
        chestScaleY = 1 + Math.sin(t * 8.4) * 0.032 * ambient
        targetSkirt = Math.sin(t * 4.2 - 0.5) * 5.5 * ambient
      } else if (mode === 'happy') {
        const cheer = Math.sin(t * 9.2) * ambient
        targetArmL = 36 + cheer * 18
        targetArmR = -36 + cheer * 18
        targetHeadRoll = Math.sin(t * 4.6) * 10.5 * ambient + eyeX * 5 * motionGain
        targetHeadY = -1.1 * ambient + Math.sin(t * 9.2) * 0.9 * ambient
        upperBodyY = -Math.abs(Math.sin(t * 4.6)) * 2.8 * ambient
        chestScaleY = 1 + Math.sin(t * 9.2) * 0.035 * ambient
        targetSkirt = Math.sin(t * 4.6 - 0.5) * 6.5 * ambient
      }

      const headYaw = stepSpring(p.headYaw, targetHeadYaw, 74, 10.5, dt)
      const headPitch = stepSpring(p.headPitch, targetHeadPitch, 74, 10.5, dt)
      const headRoll = stepSpring(p.headRoll, targetHeadRoll, 78, 10.2, dt)
      const headX = stepSpring(p.headX, targetHeadX, 86, 11.5, dt)
      const headY = stepSpring(p.headY, targetHeadY, 86, 11.5, dt)

      const headRollVel = (headRoll - p.prevHeadRoll) / dt
      const headYawVel = (headYaw - p.prevHeadYaw) / dt
      p.prevHeadRoll = headRoll
      p.prevHeadYaw = headYaw

      // 1. Antenna (Stella Classic)
      if (antennaRef.current) {
        const targetAnt = clamp(
          -headRoll * 1.15 - headRollVel * 0.24 - walkDir * 12 + Math.sin(t * 3.1) * 6.5 * ambient,
          -30,
          30,
        )
        const antennaRot = stepSpring(p.antenna, targetAnt, 118, 4.1, dt)
        antennaRef.current.style.rotate = `${antennaRot.toFixed(2)}deg`
      }

      // 2. Twin-tails (Stella Classic)
      if (hairLRef.current || hairRRef.current) {
        const breeze = Math.sin(t * 2.0) * 6.2 * ambient - walkDir * 13
        const bounceSpread =
          (mode === 'happy' || mode === 'approval' || nearHover
            ? 11 + Math.sin(t * 6.8) * 9 * ambient
            : 2.5 * ambient) * motionGain
        const targetHairL = clamp(
          -headRoll * 1.25 - headRollVel * 0.22 - headYawVel * 0.08 + breeze + bounceSpread,
          -24,
          28,
        )
        const targetHairR = clamp(
          -headRoll * 1.25 - headRollVel * 0.22 - headYawVel * 0.08 + breeze - bounceSpread,
          -28,
          24,
        )
        const hairL = stepSpring(p.hairL, targetHairL, 44, 4.8, dt)
        const hairR = stepSpring(p.hairR, targetHairR, 44, 4.8, dt)
        const hx = clamp(-headX * 1.25, -2.5, 2.5)
        if (hairLRef.current) {
          hairLRef.current.style.translate = `${hx.toFixed(2)}% ${(headY * 0.6).toFixed(2)}%`
          hairLRef.current.style.rotate = `${hairL.toFixed(2)}deg`
          hairLRef.current.style.transform = `skewX(${clamp(-hairL * 0.32, -8, 8).toFixed(2)}deg)`
        }
        if (hairRRef.current) {
          hairRRef.current.style.translate = `${hx.toFixed(2)}% ${(headY * 0.6).toFixed(2)}%`
          hairRRef.current.style.rotate = `${hairR.toFixed(2)}deg`
          hairRRef.current.style.transform = `skewX(${clamp(-hairR * 0.32, -8, 8).toFixed(2)}deg)`
        }
      }

      // 3. Long back hair curtain (Ikaros Stella)
      if (backHairRef.current) {
        const curtainBreeze = Math.sin(t * 1.85) * 4.8 * ambient - walkDir * 9
        const targetCurtain = clamp(
          -headRoll * 0.72 - headRollVel * 0.16 - headYawVel * 0.06 + curtainBreeze,
          -14,
          14,
        )
        const bh = stepSpring(p.backHair, targetCurtain, 38, 4.5, dt)
        const bhx = clamp(-headX * 1.15, -2.4, 2.4)
        backHairRef.current.style.translate = `${bhx.toFixed(2)}% ${(headY * 0.45).toFixed(2)}%`
        backHairRef.current.style.rotate = `${bh.toFixed(2)}deg`
        backHairRef.current.style.transform = `skewX(${clamp(-bh * 0.42, -6.5, 6.5).toFixed(2)}deg)`
      }

      // 4. Articulated Wings (Ikaros Stella angel wings & Sora messenger wings)
      if (wingLRef.current || wingRRef.current) {
        const isMessenger = curSpec.wingStyle === 'messenger'
        let wingFreq = isMessenger ? 3.8 : 2.35
        let wingAmp = isMessenger ? 11.5 : 8.8
        let wingLift = isMessenger ? 3.5 : 2.0
        if (isMoving) {
          wingFreq = isMessenger ? 11.2 : 6.4
          wingAmp = isMessenger ? 16 : 12.5
          wingLift = 6.5
        } else if (mode === 'happy' || mode === 'approval' || nearHover) {
          wingFreq = isMessenger ? 11.5 : 7.6
          wingAmp = isMessenger ? 16.5 : 14.5
          wingLift = isMessenger ? 8 : 7.5
        } else if (mode === 'working') {
          wingFreq = isMessenger ? 6.5 : 4.2
          wingAmp = isMessenger ? 9.5 : 7.5
          wingLift = 4.5
        }
        const wingWave = Math.sin(t * wingFreq) * wingAmp * ambient
        const targetWingL = clamp(wingLift * motionGain + wingWave + walkDir * 3.5, -14, 24)
        const targetWingR = clamp(wingLift * motionGain + wingWave - walkDir * 3.5, -14, 24)
        const wStiff = isMessenger ? 135 : 78
        const wDamp = isMessenger ? 8.2 : 6.5
        const flapL = stepSpring(p.wingL, targetWingL, wStiff, wDamp, dt)
        const flapR = stepSpring(p.wingR, targetWingR, wStiff, wDamp, dt)
        if (wingLRef.current) {
          // CSS +deg rotates left wing clockwise (wingtip lifts UP!)
          wingLRef.current.style.rotate = `${flapL.toFixed(2)}deg`
          wingLRef.current.style.scale = `${(1 - Math.abs(flapL) * 0.0042).toFixed(4)} 1`
        }
        if (wingRRef.current) {
          // CSS -deg rotates right wing counter-clockwise (wingtip lifts UP!)
          wingRRef.current.style.rotate = `${(-flapR).toFixed(2)}deg`
          wingRRef.current.style.scale = `${(1 - Math.abs(flapR) * 0.0042).toFixed(4)} 1`
        }
      }

      // 5. Articulated Tail (Kuro feline swish & Mochi upbeat Shiba wag)
      if (tailRef.current) {
        const isShiba = curSpec.tailStyle === 'shiba'
        let tailFreq = isShiba ? 4.8 : 2.3
        let tailAmp = isShiba ? 13 : 14
        if (mode === 'happy' || mode === 'approval' || nearHover) {
          tailFreq = isShiba ? 12.8 : 6.4
          tailAmp = isShiba ? 20 : 19
        } else if (mode === 'working') {
          tailFreq = isShiba ? 7.6 : 4.4
          tailAmp = isShiba ? 11 : 12.5
        } else if (isMoving) {
          tailFreq = isShiba ? 10.2 : 6.8
          tailAmp = 17
        }
        const targetTail = clamp(
          Math.sin(t * tailFreq) * tailAmp * ambient - walkDir * 8 + upperBodyRot * 0.85,
          -24,
          24,
        )
        const tailRot = stepSpring(p.tail, targetTail, isShiba ? 150 : 72, isShiba ? 7.5 : 5.8, dt)
        tailRef.current.style.rotate = `${tailRot.toFixed(2)}deg`
        tailRef.current.style.transform = `skewX(${clamp(-tailRot * (isShiba ? 0.25 : 0.45), -10, 10).toFixed(2)}deg)`
      }

      // 6. Independent Animal Ears (Kuro cat ears & Mochi Shiba ears)
      if (earLRef.current || earRRef.current) {
        if (!isPaused && now >= p.nextEarTwitchAt) {
          p.nextEarTwitchAt = now + (reducedMotionRef.current ? 3600 : 2100) + Math.random() * 2900
          const flickSide = Math.random() < 0.5 ? 1 : -1
          p.earTwitchSide = flickSide
          // Flick chosen ear playfully outward (CSS -deg for left ear, +deg for right ear)
          if (flickSide === -1) p.earL.vel -= 240 * motionGain
          else p.earR.vel += 240 * motionGain
        }
        // Alert perk-up when hovered/approval/happy (ears rotate slightly inward/tall), floppy bounce on head roll
        const alertPerk = (mode === 'approval' || mode === 'happy' || nearHover ? 4.5 : 0) * motionGain
        const idleFlutterL = Math.sin(t * 2.6 + 0.3) * 2.2 * ambient
        const idleFlutterR = Math.sin(t * 2.6 + 1.4) * 2.2 * ambient
        // Left ear safe seamless range: [-14deg outward, +8deg inward]
        const targetEarL = clamp(alertPerk - headRoll * 0.42 - headRollVel * 0.14 + idleFlutterL, -14, 8)
        // Right ear safe seamless range: [-8deg inward, +14deg outward]
        const targetEarR = clamp(-alertPerk - headRoll * 0.42 - headRollVel * 0.14 + idleFlutterR, -8, 14)
        const earL = clamp(stepSpring(p.earL, targetEarL, 145, 7.6, dt), -15, 9)
        const earR = clamp(stepSpring(p.earR, targetEarR, 145, 7.6, dt), -9, 15)
        if (earLRef.current) earLRef.current.style.rotate = `${earL.toFixed(2)}deg`
        if (earRRef.current) earRRef.current.style.rotate = `${earR.toFixed(2)}deg`
      }

      const armStiff = mode === 'working' ? 165 : nearHover ? 130 : 95
      const armDamp = mode === 'working' ? 13 : 9.8
      const armL = stepSpring(p.armL, targetArmL, armStiff, armDamp, dt)
      const armR = stepSpring(p.armR, targetArmR, armStiff, armDamp, dt)
      const skirtSway = stepSpring(p.skirt, targetSkirt, 62, 6.4, dt)

      if (mouthClosedRef.current) {
        const isTalking = !isPaused && now < talkUntilRef.current
        let mouthOpen = mode === 'happy' || mode === 'approval' || nearHover
        if (isTalking) {
          const syllable = Math.sin(t * 16.5) + 0.55 * Math.sin(t * 27.3)
          mouthOpen = syllable > -0.15
        } else if (mode === 'working' && !isPaused) {
          mouthOpen = Math.sin(t * 1.6) > 0.72
        }
        mouthClosedRef.current.style.opacity = mouthOpen ? '0' : '1'
      }

      if (upperBodyRef.current) {
        upperBodyRef.current.style.translate = `0% ${upperBodyY.toFixed(2)}%`
        upperBodyRef.current.style.rotate = `${upperBodyRot.toFixed(2)}deg`
        upperBodyRef.current.style.transform = `perspective(420px) rotateY(${(headYaw * 0.34).toFixed(2)}deg)`
      }
      if (jacketRef.current) {
        jacketRef.current.style.scale = `1 ${chestScaleY.toFixed(4)}`
      }
      if (skirtRef.current) {
        skirtRef.current.style.rotate = `${(skirtSway * 0.45).toFixed(2)}deg`
        skirtRef.current.style.transform = `skewX(${(-skirtSway * 0.85).toFixed(2)}deg)`
      }
      if (headRef.current) {
        headRef.current.style.translate = `${headX.toFixed(2)}% ${headY.toFixed(2)}%`
        headRef.current.style.rotate = `${headRoll.toFixed(2)}deg`
        headRef.current.style.transform = `perspective(360px) rotateY(${headYaw.toFixed(2)}deg) rotateX(${headPitch.toFixed(2)}deg)`
      }
      if (irisRef.current) {
        const ix = clamp(eyeX * 2.45, -2.6, 2.6)
        const iy = clamp(eyeY * 1.45, -1.6, 1.6)
        irisRef.current.style.translate = `${ix.toFixed(2)}% ${iy.toFixed(2)}%`
      }
      if (armLRef.current) {
        armLRef.current.style.rotate = `${armL.toFixed(2)}deg`
      }
      if (armRRef.current) {
        armRRef.current.style.rotate = `${armR.toFixed(2)}deg`
      }
      if (vfxWorkRef.current && mode === 'working') {
        const holoFloat = Math.sin(t * 3.1) * 1.8 * ambient
        vfxWorkRef.current.style.translate = `${(-headX * 0.45).toFixed(2)}% ${holoFloat.toFixed(2)}%`
      }
      if (vfxHappyRef.current && (mode === 'happy' || mode === 'approval')) {
        const orbitRot = Math.sin(t * 2.4) * 7.5 * ambient
        const orbitScale = 1 + Math.sin(t * 4.0) * 0.045 * ambient
        vfxHappyRef.current.style.rotate = `${orbitRot.toFixed(2)}deg`
        vfxHappyRef.current.style.scale = `${orbitScale.toFixed(4)}`
      }

      rafId = window.requestAnimationFrame(tick)
    }

    const startLoop = () => {
      if (rafId || (typeof document !== 'undefined' && document.hidden)) return
      lastTs = performance.now()
      rafId = window.requestAnimationFrame(tick)
    }

    const onVisibilityChange = () => {
      if (document.hidden) stopLoop()
      else startLoop()
    }

    startLoop()
    document.addEventListener('visibilitychange', onVisibilityChange)
    return () => {
      stopLoop()
      document.removeEventListener('visibilitychange', onVisibilityChange)
    }
  }, [framing])

  const activeEyes: 'open' | 'blink' | 'approval' | 'happy' =
    spriteState === 'happy'
      ? 'happy'
      : spriteState === 'approval'
        ? 'approval'
        : blinking
          ? 'blink'
          : 'open'

  const showWorkingVfx = spriteState === 'working' && framing === 'full'
  const showHappyVfx = spriteState === 'happy' || spriteState === 'approval'
  const { layers, pivots } = spec

  const pivotStyle = useMemo(
    () =>
      ({
        '--l2d-neck-origin': pivots.neck,
        '--l2d-waist-origin': pivots.waist,
        '--l2d-skirt-origin': pivots.skirt ?? pivots.waist,
        '--l2d-jacket-origin': pivots.jacket,
        '--l2d-arm-l-origin': pivots.armL,
        '--l2d-arm-r-origin': pivots.armR,
        '--l2d-back-hair-origin': pivots.backHair ?? '50% 36%',
        '--l2d-hair-l-origin': pivots.hairL ?? '37% 38.8%',
        '--l2d-hair-r-origin': pivots.hairR ?? '62.9% 38.8%',
        '--l2d-wing-l-origin': pivots.wingL ?? '40% 45%',
        '--l2d-wing-r-origin': pivots.wingR ?? '60% 45%',
        '--l2d-tail-origin': pivots.tail ?? '55% 65%',
        '--l2d-ear-l-origin': pivots.earL ?? '39% 18%',
        '--l2d-ear-r-origin': pivots.earR ?? '61% 18%',
        '--l2d-antenna-origin': pivots.antenna ?? '67.3% 24.6%',
        '--l2d-bust-origin': pivots.bustOrigin,
        '--l2d-bust-y': pivots.bustY,
        '--l2d-bust-scale': pivots.bustScale,
      }) as CSSProperties,
    [pivots],
  )

  return (
    <div
      ref={rootRef}
      className={`l2d-rig${framing === 'bust' ? ' is-bust' : ''}${className ? ` ${className}` : ''}`}
      style={pivotStyle}
      data-live2d={spec.id}
      data-state={spriteState}
      data-face={activeEyes}
      data-paused={paused ? 'true' : 'false'}
      aria-hidden="true"
    >
      <div className="l2d-viewport">
        {layers.tail && (
          <img
            ref={tailRef}
            className="l2d-layer l2d-tail"
            src={layers.tail}
            alt=""
            width={320}
            height={320}
            decoding="async"
            draggable={false}
          />
        )}

        <img
          className="l2d-layer l2d-legs"
          src={layers.legs}
          alt=""
          width={320}
          height={320}
          decoding="async"
          draggable={false}
        />

        {layers.skirt && (
          <img
            ref={skirtRef}
            className="l2d-layer l2d-skirt"
            src={layers.skirt}
            alt=""
            width={320}
            height={320}
            decoding="async"
            draggable={false}
          />
        )}

        <div ref={upperBodyRef} className="l2d-upper-body">
          {layers.wingLeft && (
            <img
              ref={wingLRef}
              className="l2d-layer l2d-wing-l"
              src={layers.wingLeft}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />
          )}
          {layers.wingRight && (
            <img
              ref={wingRRef}
              className="l2d-layer l2d-wing-r"
              src={layers.wingRight}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />
          )}

          {layers.backHair && (
            <img
              ref={backHairRef}
              className="l2d-layer l2d-back-hair"
              src={layers.backHair}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />
          )}
          {layers.backHairLeft && (
            <img
              ref={hairLRef}
              className="l2d-layer l2d-back-hair-l"
              src={layers.backHairLeft}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />
          )}
          {layers.backHairRight && (
            <img
              ref={hairRRef}
              className="l2d-layer l2d-back-hair-r"
              src={layers.backHairRight}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />
          )}

          <img
            ref={armLRef}
            className="l2d-layer l2d-arm-l"
            src={layers.armLeft}
            alt=""
            width={320}
            height={320}
            decoding="async"
            draggable={false}
          />
          <img
            ref={armRRef}
            className="l2d-layer l2d-arm-r"
            src={layers.armRight}
            alt=""
            width={320}
            height={320}
            decoding="async"
            draggable={false}
          />

          <img
            ref={jacketRef}
            className="l2d-layer l2d-jacket"
            src={layers.jacket}
            alt=""
            width={320}
            height={320}
            decoding="async"
            draggable={false}
          />

          <div ref={headRef} className="l2d-head-group">
            {layers.antenna && (
              <img
                ref={antennaRef}
                className="l2d-layer l2d-antenna"
                src={layers.antenna}
                alt=""
                width={320}
                height={320}
                decoding="async"
                draggable={false}
              />
            )}
            {layers.earLeft && (
              <img
                ref={earLRef}
                className="l2d-layer l2d-ear-l"
                src={layers.earLeft}
                alt=""
                width={320}
                height={320}
                decoding="async"
                draggable={false}
              />
            )}
            {layers.earRight && (
              <img
                ref={earRRef}
                className="l2d-layer l2d-ear-r"
                src={layers.earRight}
                alt=""
                width={320}
                height={320}
                decoding="async"
                draggable={false}
              />
            )}

            <img
              className="l2d-layer l2d-head-base"
              src={layers.headSclera}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />

            <div
              className={`l2d-iris-clip${activeEyes === 'open' ? ' is-visible' : ''}`}
              style={{
                WebkitMaskImage: `url('${layers.eyeMask}')`,
                maskImage: `url('${layers.eyeMask}')`,
              }}
            >
              <img
                ref={irisRef}
                className="l2d-layer l2d-iris-img"
                src={layers.eyesIris}
                alt=""
                width={320}
                height={320}
                decoding="async"
                draggable={false}
              />
            </div>

            <img
              className={`l2d-layer l2d-eye-patch${activeEyes === 'blink' ? ' is-visible' : ''}`}
              src={layers.eyesBlink}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />
            <img
              className={`l2d-layer l2d-eye-patch${activeEyes === 'approval' ? ' is-visible' : ''}`}
              src={layers.eyesApproval}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />
            <img
              className={`l2d-layer l2d-eye-patch${activeEyes === 'happy' ? ' is-visible' : ''}`}
              src={layers.eyesHappy}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />

            <img
              ref={mouthClosedRef}
              className="l2d-layer l2d-mouth-closed"
              src={layers.mouthClosed}
              alt=""
              width={320}
              height={320}
              decoding="async"
              draggable={false}
            />
          </div>

          <img
            ref={vfxWorkRef}
            className={`l2d-layer l2d-vfx l2d-vfx-working${showWorkingVfx ? ' is-visible' : ''}`}
            src={layers.vfxWorking}
            alt=""
            width={320}
            height={320}
            decoding="async"
            draggable={false}
          />

          <img
            ref={vfxHappyRef}
            className={`l2d-layer l2d-vfx l2d-vfx-happy${showHappyVfx ? ' is-visible' : ''}`}
            src={layers.vfxHappy}
            alt=""
            width={320}
            height={320}
            decoding="async"
            draggable={false}
          />
        </div>
      </div>
    </div>
  )
})
