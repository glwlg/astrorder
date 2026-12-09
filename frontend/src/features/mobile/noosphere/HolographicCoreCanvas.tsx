import { useEffect, useRef, type MutableRefObject } from 'react'

export type HoloCoreMood = 'idle' | 'listening' | 'working' | 'approval' | 'cancel' | 'edit' | 'speaking'

interface HoloPalette {
  primary: [number, number, number]
  secondary: [number, number, number]
  spark: [number, number, number]
  speed: number
  energy: number
  waveAmp: number
}

interface MorphWeights {
  listen: number
  work: number
  speak: number
  approve: number
}

const PALETTES: Record<HoloCoreMood, HoloPalette> = {
  idle: {
    primary: [56, 189, 248],
    secondary: [37, 99, 235],
    spark: [251, 191, 36],
    speed: 1.0,
    energy: 0.25,
    waveAmp: 0.2,
  },
  listening: {
    primary: [251, 146, 60],
    secondary: [250, 204, 21],
    spark: [56, 189, 248],
    speed: 2.2,
    energy: 0.94,
    waveAmp: 0.96,
  },
  working: {
    primary: [34, 211, 238],
    secondary: [129, 140, 248],
    spark: [165, 243, 252],
    speed: 2.35,
    energy: 0.78,
    waveAmp: 0.48,
  },
  approval: {
    primary: [245, 158, 11],
    secondary: [249, 115, 22],
    spark: [253, 224, 71],
    speed: 1.35,
    energy: 0.76,
    waveAmp: 0.52,
  },
  cancel: {
    primary: [239, 68, 68],
    secondary: [185, 28, 28],
    spark: [252, 165, 165],
    speed: 0.75,
    energy: 0.78,
    waveAmp: 0.45,
  },
  edit: {
    primary: [96, 165, 250],
    secondary: [37, 99, 235],
    spark: [56, 189, 248],
    speed: 1.55,
    energy: 0.72,
    waveAmp: 0.68,
  },
  speaking: {
    primary: [45, 212, 191],
    secondary: [56, 189, 248],
    spark: [253, 224, 71],
    speed: 1.85,
    energy: 0.88,
    waveAmp: 0.94,
  },
}

const OCTA_VERTS: Array<[number, number, number]> = [
  [0, -1.24, 0],
  [0, 1.24, 0],
  [1.24, 0, 0],
  [-1.24, 0, 0],
  [0, 0, 1.24],
  [0, 0, -1.24],
]

const OCTA_EDGES: Array<[number, number]> = [
  [0, 2], [0, 3], [0, 4], [0, 5],
  [1, 2], [1, 3], [1, 4], [1, 5],
  [2, 4], [4, 3], [3, 5], [5, 2],
]

interface HolographicCoreCanvasProps {
  mood: HoloCoreMood
  size?: number
  fullBleed?: boolean
  satelliteCount?: number
  audioLevelRef?: MutableRefObject<number>
  pulseSeq?: number
  className?: string
  ariaLabel?: string
}

function lerp(a: number, b: number, k: number): number {
  return a + (b - a) * k
}

function rgba(rgb: [number, number, number], a: number): string {
  return `rgba(${Math.round(rgb[0])}, ${Math.round(rgb[1])}, ${Math.round(rgb[2])}, ${Math.max(0, Math.min(1, a))})`
}

function targetMorphForMood(mood: HoloCoreMood): MorphWeights {
  return {
    listen: mood === 'listening' ? 1 : 0,
    work: mood === 'working' ? 1 : 0,
    speak: mood === 'speaking' ? 1 : 0,
    approve: mood === 'approval' ? 1 : 0,
  }
}

/**
 * Reusable 60fps 3D holographic particle core with unmistakable smooth morphological
 * transformations across states:
 *   - idle:      calm luminous Fibonacci sphere
 *   - listening: flattened acoustic lens + inward capture rings + live equatorial waveform ribbon
 *   - working:   3-axis intersecting armillary gyroscope bands + compact nucleus + fast compute comets
 *   - speaking:  harmonic cymatic vocal bloom + outward radiating sonic rings + cadence crown
 *   - approval:  sharp rotating crystalline octahedron cage + glowing vertex beacons + double-beat pulse
 */
export function HolographicCoreCanvas({
  mood,
  size = 220,
  fullBleed = false,
  satelliteCount = 0,
  audioLevelRef,
  pulseSeq = 0,
  className,
  ariaLabel = '识海语音球',
}: HolographicCoreCanvasProps) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null)
  const moodRef = useRef<HoloCoreMood>(mood)
  const satCountRef = useRef<number>(satelliteCount)
  const shockwavesRef = useRef<Array<{ age: number; maxAge: number; strength: number }>>([])
  moodRef.current = mood
  satCountRef.current = satelliteCount

  useEffect(() => {
    if (pulseSeq <= 0) return
    shockwavesRef.current.push({ age: 0, maxAge: 1.35, strength: 1.1 })
    if (shockwavesRef.current.length > 6) shockwavesRef.current.shift()
  }, [pulseSeq])

  useEffect(() => {
    const canvas = canvasRef.current
    if (!canvas) return
    let ctx: CanvasRenderingContext2D | null = null
    try {
      ctx = canvas.getContext('2d')
    } catch {
      ctx = null
    }
    if (!ctx) return

    let width = size
    let height = size
    const updateDimensions = () => {
      if (!canvas || !ctx) return
      const dpr = Math.min(window.devicePixelRatio || 1, 2)
      if (fullBleed) {
        const rect = canvas.parentElement?.getBoundingClientRect()
        width = Math.max(240, Math.round(rect?.width || window.innerWidth))
        height = Math.max(320, Math.round(rect?.height || window.innerHeight))
      } else {
        width = size
        height = size
      }
      canvas.width = Math.max(1, Math.floor(width * dpr))
      canvas.height = Math.max(1, Math.floor(height * dpr))
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0)
    }
    updateDimensions()

    const reducedMotion = window.matchMedia?.('(prefers-reduced-motion: reduce)')?.matches || false
    const particleCount = fullBleed ? 240 : size >= 220 ? 210 : 150
    const goldenAngle = Math.PI * (3 - Math.sqrt(5))
    const particles = Array.from({ length: particleCount }, (_, i) => {
      const y = 1 - (i / (particleCount - 1)) * 2
      const r = Math.sqrt(Math.max(0, 1 - y * y))
      const theta = goldenAngle * i
      const bx = Math.cos(theta) * r
      const by = y
      const bz = Math.sin(theta) * r
      const l1 = Math.abs(bx) + Math.abs(by) + Math.abs(bz) || 1
      const band = i % 3
      const bandFrac = Math.floor(i / 3) / Math.max(1, Math.floor(particleCount / 3))
      const bandAngle = bandFrac * Math.PI * 2
      const bandJitter = ((i * 7) % 11 - 5) * 0.015
      return {
        bx,
        by,
        bz,
        // Precomputed octahedron crystal projection (L1 surface)
        ox: (bx / l1) * 1.24,
        oy: (by / l1) * 1.24,
        oz: (bz / l1) * 1.24,
        band,
        bandAngle,
        bandJitter,
        theta,
        phi: Math.acos(Math.max(-1, Math.min(1, y))),
        isSpark: i % 10 === 0,
        size: i % 15 === 0 ? 2.3 : i % 5 === 0 ? 1.7 : 1.18,
      }
    })

    const dust = fullBleed
      ? Array.from({ length: 56 }, () => ({
          x: Math.random(),
          y: Math.random(),
          vx: (Math.random() - 0.5) * 0.00022,
          vy: -0.00009 - Math.random() * 0.00024,
          r: 0.65 + Math.random() * 1.4,
          a: 0.14 + Math.random() * 0.34,
          p: Math.random() * Math.PI * 2,
        }))
      : []

    const initial = PALETTES[moodRef.current] || PALETTES.idle
    const cur: HoloPalette = {
      primary: [...initial.primary],
      secondary: [...initial.secondary],
      spark: [...initial.spark],
      speed: initial.speed,
      energy: initial.energy,
      waveAmp: initial.waveAmp,
    }
    const morph: MorphWeights = targetMorphForMood(moodRef.current)

    let smoothAudio = 0
    let time = 0
    let realTime = 0
    let lastTs = 0
    let raf = 0
    let stopped = false

    const project3D = (
      x: number,
      y: number,
      z: number,
      cosY: number,
      sinY: number,
      cosX: number,
      sinX: number,
      cx: number,
      cy: number,
    ) => {
      const x1 = x * cosY + z * sinY
      const z1 = -x * sinY + z * cosY
      const y2 = y * cosX - z1 * sinX
      const z2 = y * sinX + z1 * cosX
      const persp = 480 / (480 - z2)
      return { sx: cx + x1 * persp, sy: cy + y2 * persp, z2, persp }
    }

    const drawRing = (
      cx: number,
      cy: number,
      radius: number,
      tiltX: number,
      tiltY: number,
      rotZ: number,
      segments: Array<[number, number]>,
      color: string,
      lineWidth: number,
      dashed: boolean,
    ) => {
      if (!ctx) return
      ctx.save()
      ctx.lineWidth = lineWidth
      ctx.strokeStyle = color
      if (dashed) ctx.setLineDash([5, 7])
      const cosX = Math.cos(tiltX)
      const sinX = Math.sin(tiltX)
      const cosY = Math.cos(tiltY)
      const sinY = Math.sin(tiltY)
      for (const [a0, a1] of segments) {
        ctx.beginPath()
        const steps = 46
        for (let i = 0; i <= steps; i++) {
          const a = rotZ + a0 + ((a1 - a0) * i) / steps
          const x0 = Math.cos(a) * radius
          const y0 = Math.sin(a) * radius
          const y1 = y0 * cosX
          const z1 = y0 * sinX
          const x2 = x0 * cosY + z1 * sinY
          const z2 = -x0 * sinY + z1 * cosY
          const p = 520 / (520 - z2)
          const sx = cx + x2 * p
          const sy = cy + y1 * p
          if (i === 0) ctx.moveTo(sx, sy)
          else ctx.lineTo(sx, sy)
        }
        ctx.stroke()
      }
      ctx.restore()
    }

    const renderFrame = (ts: number) => {
      if (stopped || document.hidden || !ctx) {
        raf = 0
        return
      }
      const dt = lastTs ? Math.min(0.05, (ts - lastTs) / 1000) : 0.016
      lastTs = ts

      const curMood = moodRef.current
      const target = PALETTES[curMood] || PALETTES.idle
      const targetMorph = targetMorphForMood(curMood)
      const k = Math.min(1, dt * 5.2)
      const mk = Math.min(1, dt * 4.4)
      for (let i = 0; i < 3; i++) {
        cur.primary[i] = lerp(cur.primary[i], target.primary[i], k)
        cur.secondary[i] = lerp(cur.secondary[i], target.secondary[i], k)
        cur.spark[i] = lerp(cur.spark[i], target.spark[i], k)
      }
      cur.speed = lerp(cur.speed, target.speed, k)
      cur.energy = lerp(cur.energy, target.energy, k)
      cur.waveAmp = lerp(cur.waveAmp, target.waveAmp, k)

      morph.listen = lerp(morph.listen, targetMorph.listen, mk)
      morph.work = lerp(morph.work, targetMorph.work, mk)
      morph.speak = lerp(morph.speak, targetMorph.speak, mk)
      morph.approve = lerp(morph.approve, targetMorph.approve, mk)

      const rawAudio = audioLevelRef ? audioLevelRef.current : 0
      smoothAudio = lerp(smoothAudio, rawAudio, Math.min(1, dt * 16))
      if (audioLevelRef && audioLevelRef.current > 0) {
        audioLevelRef.current = Math.max(0, audioLevelRef.current - dt * 1.4)
      }

      const effEnergy = Math.min(1.25, cur.energy + smoothAudio * 0.72)
      const effWave = Math.min(1.38, cur.waveAmp + smoothAudio * 1.05)

      if (!reducedMotion) {
        time += dt * (cur.speed + smoothAudio * 1.15)
        realTime += dt
      }

      // Speech cadence envelope for natural vocal-orb pulsation while speaking
      const speakCadence =
        morph.speak > 0.02
          ? (0.48 +
              0.28 * Math.sin(realTime * 6.4) +
              0.18 * Math.sin(realTime * 11.7 + 1.1) +
              0.12 * Math.cos(realTime * 3.3)) *
            morph.speak
          : 0

      // Double-heartbeat envelope for approval beacon
      const approveBeatCycle = (realTime * 0.85) % 1
      const approveBeat =
        morph.approve > 0.02
          ? (Math.exp(-Math.pow((approveBeatCycle - 0.12) * 14, 2)) +
              0.7 * Math.exp(-Math.pow((approveBeatCycle - 0.28) * 14, 2))) *
            morph.approve
          : 0

      const cx = width * 0.5
      const cy = height * 0.48
      const baseR = fullBleed ? Math.max(88, Math.min(148, Math.min(width, height) * 0.295)) : size * 0.285

      ctx.clearRect(0, 0, width, height)

      // 0. Deep-space floating holo-dust in fullBleed mode
      if (dust.length > 0) {
        ctx.save()
        for (const d of dust) {
          if (!reducedMotion) {
            d.x = (d.x + d.vx + 1) % 1
            d.y = (d.y + d.vy + 1) % 1
          }
          const tw = 0.55 + 0.45 * Math.sin(time * 1.4 + d.p)
          ctx.fillStyle = rgba(cur.primary, d.a * tw * 0.7)
          ctx.beginPath()
          ctx.arc(d.x * width, d.y * height, d.r, 0, Math.PI * 2)
          ctx.fill()
        }
        ctx.restore()
      }

      // 1. Ambient Core Bloom
      const bloomScale = 2.15 + morph.speak * 0.28 + speakCadence * 0.22 - morph.work * 0.16 + approveBeat * 0.25
      const bloomR = baseR * bloomScale
      const outer = ctx.createRadialGradient(cx, cy, baseR * 0.12, cx, cy, bloomR)
      outer.addColorStop(0, rgba(cur.primary, 0.3 + effEnergy * 0.16 + speakCadence * 0.12))
      outer.addColorStop(0.48, rgba(cur.secondary, 0.15 + effEnergy * 0.08))
      outer.addColorStop(1, 'rgba(0, 0, 0, 0)')
      ctx.fillStyle = outer
      ctx.beginPath()
      ctx.arc(cx, cy, bloomR, 0, Math.PI * 2)
      ctx.fill()

      // 1.5 Precision outer tick ring (expands crisply during working gyroscope mode)
      if (fullBleed) {
        const compassR = baseR * (1.48 + morph.work * 0.14 + morph.approve * 0.06)
        ctx.save()
        ctx.strokeStyle = rgba(cur.primary, 0.16 + smoothAudio * 0.14 + morph.work * 0.16)
        ctx.lineWidth = 1 + morph.work * 0.35
        ctx.beginPath()
        ctx.arc(cx, cy, compassR, 0, Math.PI * 2)
        ctx.stroke()
        const tickRot = time * (0.08 + morph.work * 0.26)
        for (let i = 0; i < 60; i++) {
          const a = tickRot + (i / 60) * Math.PI * 2
          const major = i % 10 === 0
          ctx.strokeStyle = rgba(cur.primary, (major ? 0.48 : 0.16) + morph.work * 0.15)
          ctx.lineWidth = major ? 1.5 : 0.85
          ctx.beginPath()
          ctx.moveTo(cx + Math.cos(a) * (compassR - (major ? 10 : 4)), cy + Math.sin(a) * (compassR - (major ? 10 : 4)))
          ctx.lineTo(cx + Math.cos(a) * compassR, cy + Math.sin(a) * compassR)
          ctx.stroke()
        }
        ctx.restore()
      }

      ctx.save()
      ctx.globalCompositeOperation = 'lighter'

      // 2. Circular Acoustic Spectrum Crown (morphs: subtle in idle/work, tall vocal petals in speaking, audio-reactive in listening)
      const barCount = fullBleed ? 76 : 64
      const crownScale = 1 - morph.work * 0.58 - morph.approve * 0.45
      if (crownScale > 0.12) {
        const specR = baseR * (1.12 + morph.speak * 0.08 - morph.listen * 0.04)
        for (let i = 0; i < barCount; i++) {
          const a = (i / barCount) * Math.PI * 2 - Math.PI / 2
          const sym = Math.cos(a * 6 + realTime * 3.4) * 0.5 + 0.5
          const w1 = Math.sin(i * 0.48 + time * 5.0) * 0.5 + 0.5
          const w2 = Math.cos(i * 0.9 - time * 3.6) * 0.5 + 0.5
          const wave = lerp(w1 * 0.58 + w2 * 0.42, sym * 0.65 + w1 * 0.35, morph.speak)
          const speakBoost = speakCadence * (baseR * 0.28)
          const len = (3 + wave * (6 + effWave * (baseR * 0.32)) + speakBoost) * crownScale
          const hot = i % 8 === 0
          ctx.strokeStyle = rgba(hot ? cur.spark : cur.primary, (0.22 + wave * (0.3 + effWave * 0.44)) * crownScale)
          ctx.lineWidth = hot ? 2.1 : 1.35
          ctx.beginPath()
          ctx.moveTo(cx + Math.cos(a) * specR, cy + Math.sin(a) * specR)
          ctx.lineTo(cx + Math.cos(a) * (specR + len), cy + Math.sin(a) * (specR + len))
          ctx.stroke()
        }
      }

      // 2.5 MORPH OVERLAY A — LISTENING: Inward-contracting acoustic capture rings + live equatorial waveform ribbon
      if (morph.listen > 0.04) {
        const ml = morph.listen
        for (let rIdx = 0; rIdx < 3; rIdx++) {
          const phase = (realTime * 0.72 + rIdx / 3) % 1
          // Flows INWARD from outer halo into the listening core
          const rr = baseR * (1.82 - phase * 1.06)
          const alpha = Math.sin(phase * Math.PI) * (0.42 + smoothAudio * 0.35) * ml
          ctx.strokeStyle = rgba(rIdx === 0 ? cur.spark : cur.primary, alpha)
          ctx.lineWidth = 1.6 + (1 - phase) * 1.2
          ctx.beginPath()
          ctx.arc(cx, cy, rr, 0, Math.PI * 2)
          ctx.stroke()
        }
        // Live horizontal equatorial audio waveform ribbon across the acoustic lens
        const wavePts = 64
        const ribbonHalfW = baseR * 1.48
        const amp = baseR * (0.14 + smoothAudio * 0.48) * ml
        for (let layer = 0; layer < 2; layer++) {
          ctx.beginPath()
          ctx.strokeStyle = rgba(layer === 0 ? [255, 255, 255] : cur.primary, (layer === 0 ? 0.72 : 0.45) * ml)
          ctx.lineWidth = layer === 0 ? 2.0 : 1.2
          for (let i = 0; i <= wavePts; i++) {
            const u = i / wavePts
            const x = cx + (u * 2 - 1) * ribbonHalfW
            const env = Math.sin(u * Math.PI)
            const freq = layer === 0 ? 5.5 : 8.5
            const yOff =
              Math.sin(u * Math.PI * freq + realTime * (layer === 0 ? 11.5 : -8.5)) *
              Math.cos(u * Math.PI * 2.5 - realTime * 4.2) *
              amp *
              env
            const y = cy + yOff
            if (i === 0) ctx.moveTo(x, y)
            else ctx.lineTo(x, y)
          }
          ctx.stroke()
        }
      }

      // 2.6 MORPH OVERLAY B — SPEAKING: Continuous outward-radiating sonic wave rings + harmonic twin ribbons
      if (morph.speak > 0.04) {
        const ms = morph.speak
        for (let rIdx = 0; rIdx < 3; rIdx++) {
          const phase = (realTime * 0.68 + rIdx / 3) % 1
          const ease = 1 - Math.pow(1 - phase, 2.2)
          // Flows OUTWARD radiating voice waves from the speaking orb
          const rr = baseR * (0.94 + ease * 0.96)
          const alpha = (1 - phase) * (0.5 + speakCadence * 0.35) * ms
          ctx.strokeStyle = rgba(rIdx === 1 ? cur.spark : cur.primary, alpha)
          ctx.lineWidth = 2.4 * (1 - phase * 0.65)
          ctx.beginPath()
          ctx.arc(cx, cy, rr, 0, Math.PI * 2)
          ctx.stroke()
        }
        // Smooth circular cymatic voice ribbon around the bloom perimeter
        const segs = 80
        ctx.beginPath()
        ctx.strokeStyle = rgba([255, 255, 255], (0.55 + speakCadence * 0.3) * ms)
        ctx.lineWidth = 1.9
        for (let i = 0; i <= segs; i++) {
          const a = (i / segs) * Math.PI * 2
          const lobe =
            Math.sin(a * 5 + realTime * 5.2) * (0.08 + speakCadence * 0.14) +
            Math.cos(a * 3 - realTime * 3.8) * (0.05 + speakCadence * 0.08)
          const rr = baseR * (1.16 + lobe)
          const x = cx + Math.cos(a) * rr
          const y = cy + Math.sin(a) * rr
          if (i === 0) ctx.moveTo(x, y)
          else ctx.lineTo(x, y)
        }
        ctx.closePath()
        ctx.stroke()
      }

      // 3. Tilted 3D Gyroscopic Gimbal Rings (unfold dramatically in working mode!)
      const gimbalSpread = 1 + morph.work * 0.16
      drawRing(
        cx,
        cy,
        baseR * 1.28 * gimbalSpread,
        0.58 + morph.work * 0.25,
        0.26,
        time * (0.62 + morph.work * 0.95),
        [
          [0, 1.45],
          [2.05, 3.6],
          [4.3, 5.65],
        ],
        rgba(cur.primary, 0.56 + morph.work * 0.34),
        1.75 + morph.work * 0.7,
        false,
      )
      drawRing(
        cx,
        cy,
        baseR * 1.41 * gimbalSpread,
        -0.66 - morph.work * 0.22,
        -0.34,
        -time * (0.46 + morph.work * 0.9),
        [
          [0.15, 2.2],
          [3.0, 5.2],
        ],
        rgba(cur.spark, 0.44 + morph.work * 0.34),
        1.35 + morph.work * 0.55,
        true,
      )
      // Third orthogonal precision gimbal + fast orbiting compute comets visible in working mode
      if (morph.work > 0.05) {
        const mw = morph.work
        drawRing(
          cx,
          cy,
          baseR * 1.15 * gimbalSpread,
          Math.PI * 0.42,
          0.78,
          time * 1.65,
          [
            [0.1, 1.85],
            [3.2, 4.95],
          ],
          rgba([255, 255, 255], 0.58 * mw),
          1.7,
          false,
        )
        const cometOrbits = [
          { r: baseR * 1.28 * gimbalSpread, tx: 0.83, ty: 0.26, speed: 2.4, phase: 0 },
          { r: baseR * 1.41 * gimbalSpread, tx: -0.88, ty: -0.34, speed: -2.0, phase: 2.1 },
          { r: baseR * 1.15 * gimbalSpread, tx: Math.PI * 0.42, ty: 0.78, speed: 2.9, phase: 4.2 },
        ]
        for (const orb of cometOrbits) {
          const cosTX = Math.cos(orb.tx)
          const sinTX = Math.sin(orb.tx)
          const cosTY = Math.cos(orb.ty)
          const sinTY = Math.sin(orb.ty)
          const headAngle = realTime * orb.speed + orb.phase
          // Draw luminous comet trail behind head
          ctx.beginPath()
          for (let s = 0; s <= 14; s++) {
            const a = headAngle - (s / 14) * 0.65 * Math.sign(orb.speed)
            const x0 = Math.cos(a) * orb.r
            const y0 = Math.sin(a) * orb.r
            const y1 = y0 * cosTX
            const z1 = y0 * sinTX
            const x2 = x0 * cosTY + z1 * sinTY
            const z2 = -x0 * sinTY + z1 * cosTY
            const p = 520 / (520 - z2)
            const sx = cx + x2 * p
            const sy = cy + y1 * p
            if (s === 0) ctx.moveTo(sx, sy)
            else ctx.lineTo(sx, sy)
          }
          ctx.strokeStyle = rgba(cur.spark, 0.65 * mw)
          ctx.lineWidth = 2.4
          ctx.stroke()

          // Glowing head bead
          const hx0 = Math.cos(headAngle) * orb.r
          const hy0 = Math.sin(headAngle) * orb.r
          const hy1 = hy0 * cosTX
          const hz1 = hy0 * sinTX
          const hx2 = hx0 * cosTY + hz1 * sinTY
          const hz2 = -hx0 * sinTY + hz1 * cosTY
          const hp = 520 / (520 - hz2)
          const hsx = cx + hx2 * hp
          const hsy = cy + hy1 * hp
          ctx.fillStyle = rgba(cur.primary, 0.45 * mw)
          ctx.beginPath()
          ctx.arc(hsx, hsy, 8.5, 0, Math.PI * 2)
          ctx.fill()
          ctx.fillStyle = rgba([255, 255, 255], 0.96 * mw)
          ctx.beginPath()
          ctx.arc(hsx, hsy, 3.2, 0, Math.PI * 2)
          ctx.fill()
        }
      }

      // 4. Inner Volumetric Plasma Core (compresses into dense nucleus when working, blooms when speaking)
      const coreScale =
        1 -
        morph.work * 0.28 +
        morph.speak * 0.14 +
        speakCadence * 0.16 +
        approveBeat * 0.18 +
        Math.sin(time * 2.7) * (0.03 + effEnergy * 0.05) +
        smoothAudio * 0.09
      const innerR = baseR * 0.94 * coreScale
      const inner = ctx.createRadialGradient(cx, cy, 2, cx, cy, innerR)
      inner.addColorStop(0, rgba([255, 255, 255], 0.66 + effEnergy * 0.2 + morph.work * 0.14))
      inner.addColorStop(0.24, rgba(cur.spark, 0.48 + effEnergy * 0.2))
      inner.addColorStop(0.58, rgba(cur.primary, 0.3 + effEnergy * 0.16))
      inner.addColorStop(1, 'rgba(0, 0, 0, 0)')
      ctx.fillStyle = inner
      ctx.beginPath()
      ctx.arc(cx, cy, innerR, 0, Math.PI * 2)
      ctx.fill()

      // 5. 3D Morphing Particle Cloud (Idle Sphere <-> Listening Dish <-> Working Gyroscope <-> Speaking Bloom <-> Approval Crystal)
      const rotY = time * (0.54 + morph.work * 0.65 - morph.approve * 0.15)
      const rotX = Math.sin(time * 0.3) * 0.3 + morph.listen * 0.22 + morph.approve * 0.18
      const cosY = Math.cos(rotY)
      const sinY = Math.sin(rotY)
      const cosX = Math.cos(rotX)
      const sinX = Math.sin(rotX)

      const projected: Array<{
        sx: number
        sy: number
        z2: number
        depth: number
        size: number
        isSpark: boolean
        persp: number
      }> = []
      const frontNodes: typeof projected = []

      const idleWeight = Math.max(0, 1 - morph.listen - morph.work - morph.speak - morph.approve)

      for (let i = 0; i < particles.length; i++) {
        const p = particles[i]

        // Form 0: Idle smooth Fibonacci sphere
        const idleDisp = Math.sin(p.theta * 3 + time * 2.1) * Math.cos(p.phi * 4 - time * 1.5) * 0.042
        const rIdle = 0.94 + idleDisp
        let mx = p.bx * rIdle * idleWeight
        let my = p.by * rIdle * idleWeight
        let mz = p.bz * rIdle * idleWeight

        // Form 1: Listening acoustic lens (compressed Y, taut pulsing equator, concave polar pull)
        if (morph.listen > 0.001) {
          const eqPull = 1.06 + smoothAudio * 0.22 + Math.sin(p.theta * 4 + realTime * 7.5) * (0.04 + smoothAudio * 0.12)
          const polarSuck = 0.64 - smoothAudio * 0.14
          mx += p.bx * eqPull * morph.listen
          my += p.by * polarSuck * morph.listen
          mz += p.bz * eqPull * morph.listen
        }

        // Form 2: Working 3-axis intersecting gyroscope bands (armillary computing sphere!)
        if (morph.work > 0.001) {
          const spinDir = p.band === 1 ? -1 : 1
          const a = p.bandAngle + realTime * (1.8 + p.band * 0.55) * spinDir
          const ringR = 1.04 + p.bandJitter
          let gx = Math.cos(a) * ringR
          let gy = p.bandJitter * 2.2
          let gz = Math.sin(a) * ringR
          if (p.band === 1) {
            // Tilt +60 deg around X
            const c = 0.5
            const s = 0.866
            const ny = gy * c - gz * s
            const nz = gy * s + gz * c
            gy = ny
            gz = nz
          } else if (p.band === 2) {
            // Tilt -60 deg around Z
            const c = 0.5
            const s = -0.866
            const nx = gx * c - gy * s
            const ny = gx * s + gy * c
            gx = nx
            gy = ny
          }
          mx += gx * morph.work
          my += gy * morph.work
          mz += gz * morph.work
        }

        // Form 3: Speaking cymatic vocal bloom (multi-lobed harmonic standing waves)
        if (morph.speak > 0.001) {
          const harm =
            Math.sin(p.phi * 4 - realTime * 5.6) * Math.cos(p.theta * 3 + realTime * 3.8) * (0.16 + speakCadence * 0.22) +
            Math.sin(p.theta * 5 - realTime * 6.8) * (0.06 + speakCadence * 0.09)
          const rSpeak = 1.02 + speakCadence * 0.12 + harm
          mx += p.bx * rSpeak * morph.speak
          my += p.by * rSpeak * morph.speak
          mz += p.bz * rSpeak * morph.speak
        }

        // Form 4: Approval crystalline octahedron (sharp geometric diamond)
        if (morph.approve > 0.001) {
          const beatScale = 1 + approveBeat * 0.12
          mx += p.ox * beatScale * morph.approve
          my += p.oy * beatScale * morph.approve
          mz += p.oz * beatScale * morph.approve
        }

        const proj = project3D(mx * baseR, my * baseR, mz * baseR, cosY, sinY, cosX, sinX, cx, cy)
        const item = {
          sx: proj.sx,
          sy: proj.sy,
          z2: proj.z2,
          depth: (proj.z2 / baseR + 1) * 0.5,
          size: p.size,
          isSpark: p.isSpark,
          persp: proj.persp,
        }
        projected.push(item)
        if (item.depth > 0.54 && i % 2 === 0) frontNodes.push(item)
      }

      // 5.5 MORPH OVERLAY C — APPROVAL: Crisp 3D Wireframe Crystalline Octahedron Cage + Vertex Beacons
      if (morph.approve > 0.04) {
        const ma = morph.approve
        const beatScale = 1 + approveBeat * 0.12
        const verts = OCTA_VERTS.map(([vx, vy, vz]) =>
          project3D(vx * baseR * beatScale, vy * baseR * beatScale, vz * baseR * beatScale, cosY, sinY, cosX, sinX, cx, cy),
        )
        ctx.strokeStyle = rgba(cur.spark, (0.52 + approveBeat * 0.35) * ma)
        ctx.lineWidth = 1.8
        for (const [aIdx, bIdx] of OCTA_EDGES) {
          const va = verts[aIdx]
          const vb = verts[bIdx]
          ctx.beginPath()
          ctx.moveTo(va.sx, va.sy)
          ctx.lineTo(vb.sx, vb.sy)
          ctx.stroke()
        }
        for (const v of verts) {
          ctx.fillStyle = rgba(cur.primary, (0.45 + approveBeat * 0.3) * ma)
          ctx.beginPath()
          ctx.arc(v.sx, v.sy, 7.5, 0, Math.PI * 2)
          ctx.fill()
          ctx.fillStyle = rgba([255, 255, 255], 0.95 * ma)
          ctx.beginPath()
          ctx.arc(v.sx, v.sy, 2.8, 0, Math.PI * 2)
          ctx.fill()
        }
      }

      const linkDistSq = baseR * 0.31 * (baseR * 0.31)
      ctx.lineWidth = 0.8
      for (let i = 0; i < frontNodes.length; i++) {
        const a = frontNodes[i]
        let links = 0
        for (let j = i + 1; j < frontNodes.length; j++) {
          const b = frontNodes[j]
          const dx = a.sx - b.sx
          const dy = a.sy - b.sy
          const d2 = dx * dx + dy * dy
          if (d2 < linkDistSq) {
            const fade = (1 - d2 / linkDistSq) * Math.min(a.depth, b.depth)
            ctx.strokeStyle = rgba(cur.primary, fade * (0.3 + effEnergy * 0.28))
            ctx.beginPath()
            ctx.moveTo(a.sx, a.sy)
            ctx.lineTo(b.sx, b.sy)
            ctx.stroke()
            links++
            if (links >= 2) break
          }
        }
      }

      projected.sort((a, b) => a.z2 - b.z2)
      for (const item of projected) {
        const alpha = 0.16 + item.depth * (0.76 + effEnergy * 0.12)
        const rad = item.size * item.persp * (0.62 + item.depth * 0.62)
        const col = item.isSpark ? cur.spark : item.depth > 0.72 ? cur.primary : cur.secondary
        ctx.fillStyle = rgba(col, alpha * 0.36)
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad * 2.2, 0, Math.PI * 2)
        ctx.fill()
        ctx.fillStyle = item.depth > 0.82 ? rgba([255, 255, 255], alpha * 0.92) : rgba(col, alpha)
        ctx.beginPath()
        ctx.arc(item.sx, item.sy, rad, 0, Math.PI * 2)
        ctx.fill()
      }

      // 6. Orbiting Job Satellites
      const sats = Math.min(satCountRef.current, 4)
      if (sats > 0) {
        const satOrbit = baseR * 1.56
        for (let i = 0; i < sats; i++) {
          const a = time * 0.92 + (i / sats) * Math.PI * 2
          const sx = cx + Math.cos(a) * satOrbit
          const sy = cy + Math.sin(a) * satOrbit * 0.78
          ctx.fillStyle = rgba(cur.spark, 0.38)
          ctx.beginPath()
          ctx.arc(sx, sy, 7.5, 0, Math.PI * 2)
          ctx.fill()
          ctx.fillStyle = 'rgba(255,255,255,0.95)'
          ctx.beginPath()
          ctx.arc(sx, sy, 3, 0, Math.PI * 2)
          ctx.fill()
        }
      }

      // 7. Expanding Shockwaves
      const waves = shockwavesRef.current
      for (let i = waves.length - 1; i >= 0; i--) {
        const sw = waves[i]
        sw.age += dt
        if (sw.age >= sw.maxAge) {
          waves.splice(i, 1)
          continue
        }
        const prog = sw.age / sw.maxAge
        const ease = 1 - Math.pow(1 - prog, 3)
        const rr = baseR * (0.95 + ease * 1.15)
        ctx.strokeStyle = rgba(cur.primary, (1 - prog) * 0.55 * sw.strength)
        ctx.lineWidth = 2.2 * (1 - prog * 0.7)
        ctx.beginPath()
        ctx.arc(cx, cy, rr, 0, Math.PI * 2)
        ctx.stroke()
      }

      ctx.restore()
      raf = requestAnimationFrame(renderFrame)
    }

    const onVisibility = () => {
      if (!document.hidden && !raf && !stopped) {
        lastTs = 0
        raf = requestAnimationFrame(renderFrame)
      }
    }
    window.addEventListener('resize', updateDimensions)
    document.addEventListener('visibilitychange', onVisibility)
    raf = requestAnimationFrame(renderFrame)

    return () => {
      stopped = true
      window.removeEventListener('resize', updateDimensions)
      document.removeEventListener('visibilitychange', onVisibility)
      if (raf) cancelAnimationFrame(raf)
    }
  }, [audioLevelRef, fullBleed, size])

  return (
    <canvas
      ref={canvasRef}
      className={className}
      style={fullBleed ? { width: '100%', height: '100%', display: 'block' } : { width: size, height: size, display: 'block' }}
      role="img"
      aria-label={ariaLabel}
    />
  )
}
