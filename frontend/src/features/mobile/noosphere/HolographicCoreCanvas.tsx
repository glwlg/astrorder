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

const PALETTES: Record<HoloCoreMood, HoloPalette> = {
  idle: {
    primary: [56, 189, 248],
    secondary: [37, 99, 235],
    spark: [251, 191, 36],
    speed: 1.0,
    energy: 0.25,
    waveAmp: 0.22,
  },
  listening: {
    primary: [251, 146, 60],
    secondary: [250, 204, 21],
    spark: [56, 189, 248],
    speed: 2.3,
    energy: 0.94,
    waveAmp: 0.98,
  },
  working: {
    primary: [34, 211, 238],
    secondary: [129, 140, 248],
    spark: [96, 165, 250],
    speed: 2.0,
    energy: 0.7,
    waveAmp: 0.56,
  },
  approval: {
    primary: [245, 158, 11],
    secondary: [249, 115, 22],
    spark: [251, 113, 133],
    speed: 1.45,
    energy: 0.74,
    waveAmp: 0.62,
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
    speed: 1.78,
    energy: 0.85,
    waveAmp: 0.88,
  },
}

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
  return `rgba(${Math.round(rgb[0])}, ${Math.round(rgb[1])}, ${Math.round(rgb[2])}, ${a})`
}

/**
 * Reusable 60fps 3D Fibonacci-lattice holographic particle sphere with tilted gyroscopic
 * telemetry rings, real-time audio-reactive acoustic crown, and expanding shockwaves.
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
      return {
        bx: Math.cos(theta) * r,
        by: y,
        bz: Math.sin(theta) * r,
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

    let smoothAudio = 0
    let time = 0
    let lastTs = 0
    let raf = 0
    let stopped = false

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

      const target = PALETTES[moodRef.current] || PALETTES.idle
      const k = Math.min(1, dt * 5.2)
      for (let i = 0; i < 3; i++) {
        cur.primary[i] = lerp(cur.primary[i], target.primary[i], k)
        cur.secondary[i] = lerp(cur.secondary[i], target.secondary[i], k)
        cur.spark[i] = lerp(cur.spark[i], target.spark[i], k)
      }
      cur.speed = lerp(cur.speed, target.speed, k)
      cur.energy = lerp(cur.energy, target.energy, k)
      cur.waveAmp = lerp(cur.waveAmp, target.waveAmp, k)

      const rawAudio = audioLevelRef ? audioLevelRef.current : 0
      smoothAudio = lerp(smoothAudio, rawAudio, Math.min(1, dt * 16))
      if (audioLevelRef && audioLevelRef.current > 0) {
        audioLevelRef.current = Math.max(0, audioLevelRef.current - dt * 1.4)
      }

      const effEnergy = Math.min(1.25, cur.energy + smoothAudio * 0.72)
      const effWave = Math.min(1.35, cur.waveAmp + smoothAudio * 1.05)

      if (!reducedMotion) time += dt * (cur.speed + smoothAudio * 1.15)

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
      const bloomR = baseR * 2.15
      const outer = ctx.createRadialGradient(cx, cy, baseR * 0.14, cx, cy, bloomR)
      outer.addColorStop(0, rgba(cur.primary, 0.3 + effEnergy * 0.16))
      outer.addColorStop(0.48, rgba(cur.secondary, 0.15 + effEnergy * 0.08))
      outer.addColorStop(1, 'rgba(0, 0, 0, 0)')
      ctx.fillStyle = outer
      ctx.beginPath()
      ctx.arc(cx, cy, bloomR, 0, Math.PI * 2)
      ctx.fill()

      // 1.5 Precision outer tick ring (pure geometry, zero text)
      if (fullBleed) {
        const compassR = baseR * 1.48
        ctx.save()
        ctx.strokeStyle = rgba(cur.primary, 0.18 + smoothAudio * 0.12)
        ctx.lineWidth = 1
        ctx.beginPath()
        ctx.arc(cx, cy, compassR, 0, Math.PI * 2)
        ctx.stroke()
        const tickRot = time * 0.08
        for (let i = 0; i < 60; i++) {
          const a = tickRot + (i / 60) * Math.PI * 2
          const major = i % 10 === 0
          ctx.strokeStyle = rgba(cur.primary, major ? 0.48 : 0.16)
          ctx.lineWidth = major ? 1.5 : 0.85
          ctx.beginPath()
          ctx.moveTo(cx + Math.cos(a) * (compassR - (major ? 10 : 4)), cy + Math.sin(a) * (compassR - (major ? 10 : 4)))
          ctx.lineTo(cx + Math.cos(a) * compassR, cy + Math.sin(a) * compassR)
          ctx.stroke()
        }
        ctx.restore()
      }

      // 2. Circular Acoustic Spectrum Bars
      ctx.save()
      ctx.globalCompositeOperation = 'lighter'
      const barCount = fullBleed ? 76 : 64
      const specR = baseR * 1.14
      for (let i = 0; i < barCount; i++) {
        const a = (i / barCount) * Math.PI * 2 - Math.PI / 2
        const w1 = Math.sin(i * 0.48 + time * 5.0) * 0.5 + 0.5
        const w2 = Math.cos(i * 0.9 - time * 3.6) * 0.5 + 0.5
        const wave = w1 * 0.58 + w2 * 0.42
        const len = 3.5 + wave * (7 + effWave * (baseR * 0.34))
        const hot = i % 8 === 0
        ctx.strokeStyle = rgba(hot ? cur.spark : cur.primary, 0.24 + wave * (0.3 + effWave * 0.42))
        ctx.lineWidth = hot ? 2.1 : 1.35
        ctx.beginPath()
        ctx.moveTo(cx + Math.cos(a) * specR, cy + Math.sin(a) * specR)
        ctx.lineTo(cx + Math.cos(a) * (specR + len), cy + Math.sin(a) * (specR + len))
        ctx.stroke()
      }

      // 3. Tilted 3D Gyroscopic Rings
      drawRing(
        cx,
        cy,
        baseR * 1.31,
        0.58,
        0.26,
        time * 0.62,
        [
          [0, 1.45],
          [2.05, 3.6],
          [4.3, 5.65],
        ],
        rgba(cur.primary, 0.58),
        1.75,
        false,
      )
      drawRing(
        cx,
        cy,
        baseR * 1.41,
        -0.66,
        -0.34,
        -time * 0.46,
        [
          [0.15, 2.2],
          [3.0, 5.2],
        ],
        rgba(cur.spark, 0.44),
        1.35,
        true,
      )

      // 4. Inner Volumetric Plasma Core
      const pulse = 1 + Math.sin(time * 2.7) * (0.03 + effEnergy * 0.05) + smoothAudio * 0.09
      const inner = ctx.createRadialGradient(cx, cy, 2, cx, cy, baseR * 0.96 * pulse)
      inner.addColorStop(0, rgba([255, 255, 255], 0.64 + effEnergy * 0.2))
      inner.addColorStop(0.24, rgba(cur.spark, 0.48 + effEnergy * 0.2))
      inner.addColorStop(0.58, rgba(cur.primary, 0.3 + effEnergy * 0.16))
      inner.addColorStop(1, 'rgba(0, 0, 0, 0)')
      ctx.fillStyle = inner
      ctx.beginPath()
      ctx.arc(cx, cy, baseR * 0.96 * pulse, 0, Math.PI * 2)
      ctx.fill()

      // 5. 3D Fibonacci Lattice Particle Sphere + Front Neural Links
      const rotY = time * 0.54
      const rotX = Math.sin(time * 0.3) * 0.3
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

      for (let i = 0; i < particles.length; i++) {
        const p = particles[i]
        const disp =
          Math.sin(p.theta * 3 + time * 2.5) *
          Math.cos(p.phi * 4 - time * 1.9) *
          (0.038 + effEnergy * 0.085)
        const r = baseR * (0.94 + disp)
        const x0 = p.bx * r
        const y0 = p.by * r
        const z0 = p.bz * r
        const x1 = x0 * cosY + z0 * sinY
        const z1 = -x0 * sinY + z0 * cosY
        const y2 = y0 * cosX - z1 * sinX
        const z2 = y0 * sinX + z1 * cosX
        const persp = 480 / (480 - z2)
        const item = {
          sx: cx + x1 * persp,
          sy: cy + y2 * persp,
          z2,
          depth: (z2 / baseR + 1) * 0.5,
          size: p.size,
          isSpark: p.isSpark,
          persp,
        }
        projected.push(item)
        if (item.depth > 0.54 && i % 2 === 0) frontNodes.push(item)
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
