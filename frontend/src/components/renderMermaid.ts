type MermaidModule = typeof import('mermaid').default

let mermaidPromise: Promise<MermaidModule> | null = null
let nextId = 0
let renderQueue = Promise.resolve()

function loadMermaid(): Promise<MermaidModule> {
  if (!mermaidPromise) {
    mermaidPromise = import('mermaid')
      .then(({ default: mermaid }) => {
        mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: 'default' })
        return mermaid
      })
      .catch((error) => {
        mermaidPromise = null
        throw error
      })
  }
  return mermaidPromise
}

export function renderMermaid(code: string) {
  const render = renderQueue.then(async () => {
    let timer: ReturnType<typeof setTimeout> | undefined
    try {
      const mermaid = await loadMermaid()
      return await Promise.race([
        mermaid.render(`mermaid-${++nextId}`, code),
        new Promise<never>((_, reject) => {
          timer = setTimeout(() => reject(new Error('图表渲染超时')), 8000)
        }),
      ])
    } finally {
      clearTimeout(timer)
    }
  })

  renderQueue = render.then(() => undefined, () => undefined)
  return render
}
