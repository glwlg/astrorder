export type ArcadeGameId = 'gomoku' | 'tictactoe' | 'connect4' | 'rps'
export type ArcadeDifficulty = 'chill' | 'serious'
export type StoneOwner = 0 | 1 | 2 // 0 = empty, 1 = player, 2 = bot
export type GameOutcome = 'playing' | 'player' | 'bot' | 'draw'

export interface ArcadeGameMeta {
  id: ArcadeGameId
  label: string
  shortHint: string
}

export const ARCADE_GAMES: readonly ArcadeGameMeta[] = [
  { id: 'gomoku', label: '五子棋', shortHint: '13×13 先连五子胜' },
  { id: 'tictactoe', label: '井字棋', shortHint: '3×3 三连即胜' },
  { id: 'connect4', label: '四子棋', shortHint: '7×6 重力落子四连胜' },
  { id: 'rps', label: '猜拳', shortHint: '三局两胜 5 秒一局' },
]

export interface GameScoreRecord {
  wins: number
  losses: number
  draws: number
}

export type ArcadeScoreboard = Record<ArcadeGameId, GameScoreRecord>

const SCORE_STORAGE_KEY = 'astrorder:bot-arcade-scores'

export function emptyScoreboard(): ArcadeScoreboard {
  return {
    gomoku: { wins: 0, losses: 0, draws: 0 },
    tictactoe: { wins: 0, losses: 0, draws: 0 },
    connect4: { wins: 0, losses: 0, draws: 0 },
    rps: { wins: 0, losses: 0, draws: 0 },
  }
}

export function readArcadeScoreboard(): ArcadeScoreboard {
  const base = emptyScoreboard()
  try {
    const raw = localStorage.getItem(SCORE_STORAGE_KEY)
    if (!raw) return base
    const parsed = JSON.parse(raw) as Partial<Record<ArcadeGameId, Partial<GameScoreRecord>>>
    for (const id of ['gomoku', 'tictactoe', 'connect4', 'rps'] as const) {
      const rec = parsed?.[id]
      if (!rec) continue
      base[id] = {
        wins: Number.isFinite(rec.wins) ? Math.max(0, Number(rec.wins)) : 0,
        losses: Number.isFinite(rec.losses) ? Math.max(0, Number(rec.losses)) : 0,
        draws: Number.isFinite(rec.draws) ? Math.max(0, Number(rec.draws)) : 0,
      }
    }
  } catch {
    // Ignore restricted storage environments.
  }
  return base
}

export function writeArcadeScoreboard(scores: ArcadeScoreboard): void {
  try {
    localStorage.setItem(SCORE_STORAGE_KEY, JSON.stringify(scores))
  } catch {
    // Ignore storage write errors.
  }
}

/* ============================================================================
 * 1. Gomoku (五子棋 · 13×13)
 * ============================================================================ */

export const GOMOKU_SIZE = 13

export const GOMOKU_STAR_POINTS: ReadonlySet<number> = new Set([
  3 * GOMOKU_SIZE + 3,
  3 * GOMOKU_SIZE + 9,
  6 * GOMOKU_SIZE + 6,
  9 * GOMOKU_SIZE + 3,
  9 * GOMOKU_SIZE + 9,
])

export function createGomokuBoard(): StoneOwner[] {
  return Array<StoneOwner>(GOMOKU_SIZE * GOMOKU_SIZE).fill(0)
}

const DIRS_4: ReadonlyArray<readonly [number, number]> = [
  [0, 1],
  [1, 0],
  [1, 1],
  [1, -1],
]

export function checkGomokuResult(board: readonly StoneOwner[]): {
  outcome: GameOutcome
  winCells: number[]
} {
  for (let r = 0; r < GOMOKU_SIZE; r += 1) {
    for (let c = 0; c < GOMOKU_SIZE; c += 1) {
      const owner = board[r * GOMOKU_SIZE + c]
      if (owner === 0) continue
      for (const [dr, dc] of DIRS_4) {
        const prevR = r - dr
        const prevC = c - dc
        if (
          prevR >= 0 &&
          prevR < GOMOKU_SIZE &&
          prevC >= 0 &&
          prevC < GOMOKU_SIZE &&
          board[prevR * GOMOKU_SIZE + prevC] === owner
        ) {
          continue
        }
        const line = [r * GOMOKU_SIZE + c]
        let nr = r + dr
        let nc = c + dc
        while (
          nr >= 0 &&
          nr < GOMOKU_SIZE &&
          nc >= 0 &&
          nc < GOMOKU_SIZE &&
          board[nr * GOMOKU_SIZE + nc] === owner
        ) {
          line.push(nr * GOMOKU_SIZE + nc)
          nr += dr
          nc += dc
        }
        if (line.length >= 5) {
          return {
            outcome: owner === 1 ? 'player' : 'bot',
            winCells: line,
          }
        }
      }
    }
  }
  if (board.every((cell) => cell !== 0)) {
    return { outcome: 'draw', winCells: [] }
  }
  return { outcome: 'playing', winCells: [] }
}

function scoreGomokuDirection(
  board: readonly StoneOwner[],
  r: number,
  c: number,
  dr: number,
  dc: number,
  who: 1 | 2,
): number {
  let count = 1
  let openEnds = 0

  let nr = r + dr
  let nc = c + dc
  while (
    nr >= 0 &&
    nr < GOMOKU_SIZE &&
    nc >= 0 &&
    nc < GOMOKU_SIZE &&
    board[nr * GOMOKU_SIZE + nc] === who
  ) {
    count += 1
    nr += dr
    nc += dc
  }
  if (nr >= 0 && nr < GOMOKU_SIZE && nc >= 0 && nc < GOMOKU_SIZE && board[nr * GOMOKU_SIZE + nc] === 0) {
    openEnds += 1
  }

  nr = r - dr
  nc = c - dc
  while (
    nr >= 0 &&
    nr < GOMOKU_SIZE &&
    nc >= 0 &&
    nc < GOMOKU_SIZE &&
    board[nr * GOMOKU_SIZE + nc] === who
  ) {
    count += 1
    nr -= dr
    nc -= dc
  }
  if (nr >= 0 && nr < GOMOKU_SIZE && nc >= 0 && nc < GOMOKU_SIZE && board[nr * GOMOKU_SIZE + nc] === 0) {
    openEnds += 1
  }

  if (count >= 5) return 100_000
  if (count === 4) {
    if (openEnds === 2) return 18_000
    if (openEnds === 1) return 3_600
    return 0
  }
  if (count === 3) {
    if (openEnds === 2) return 1_800
    if (openEnds === 1) return 260
    return 0
  }
  if (count === 2) {
    if (openEnds === 2) return 160
    if (openEnds === 1) return 30
    return 0
  }
  return openEnds === 2 ? 12 : 4
}

function evaluateGomokuCell(board: readonly StoneOwner[], r: number, c: number, who: 1 | 2): number {
  let total = 0
  let openThrees = 0
  let fours = 0
  for (const [dr, dc] of DIRS_4) {
    const dirScore = scoreGomokuDirection(board, r, c, dr, dc, who)
    total += dirScore
    if (dirScore >= 3_600 && dirScore < 100_000) fours += 1
    if (dirScore === 1_800) openThrees += 1
  }
  // Fork bonuses (double three or four+three)
  if (fours >= 2) total += 16_000
  else if (fours >= 1 && openThrees >= 1) total += 10_000
  else if (openThrees >= 2) total += 6_000
  return total
}

export function pickGomokuMove(
  board: readonly StoneOwner[],
  difficulty: ArcadeDifficulty,
  rng: () => number = Math.random,
): { index: number; playerThreat: boolean } {
  const candidates = new Set<number>()
  let hasStone = false

  for (let r = 0; r < GOMOKU_SIZE; r += 1) {
    for (let c = 0; c < GOMOKU_SIZE; c += 1) {
      if (board[r * GOMOKU_SIZE + c] === 0) continue
      hasStone = true
      for (let dr = -2; dr <= 2; dr += 1) {
        for (let dc = -2; dc <= 2; dc += 1) {
          const nr = r + dr
          const nc = c + dc
          if (nr < 0 || nr >= GOMOKU_SIZE || nc < 0 || nc >= GOMOKU_SIZE) continue
          const idx = nr * GOMOKU_SIZE + nc
          if (board[idx] === 0) candidates.add(idx)
        }
      }
    }
  }

  if (!hasStone) {
    const mid = Math.floor(GOMOKU_SIZE / 2)
    return { index: mid * GOMOKU_SIZE + mid, playerThreat: false }
  }

  if (candidates.size === 0) {
    const firstEmpty = board.findIndex((c) => c === 0)
    return { index: firstEmpty, playerThreat: false }
  }

  const center = (GOMOKU_SIZE - 1) / 2
  const scored: Array<{ idx: number; score: number; attack: number; defense: number }> = []
  let maxPlayerThreat = 0

  for (const idx of candidates) {
    const r = Math.floor(idx / GOMOKU_SIZE)
    const c = idx % GOMOKU_SIZE
    const attack = evaluateGomokuCell(board, r, c, 2)
    const defense = evaluateGomokuCell(board, r, c, 1)
    if (defense > maxPlayerThreat) maxPlayerThreat = defense

    const centerBias = Math.max(0, 12 - (Math.abs(r - center) + Math.abs(c - center)))
    // Immediate win always trumps; immediate block of player 4/5 comes right next
    const combined =
      attack >= 100_000
        ? 1_000_000 + attack
        : defense >= 100_000
          ? 500_000 + defense
          : attack >= 18_000
            ? 250_000 + attack
            : defense >= 18_000
              ? 180_000 + defense
              : attack * 1.12 + defense * (difficulty === 'serious' ? 1.06 : 0.92) + centerBias

    scored.push({
      idx,
      score: combined + rng() * (difficulty === 'serious' ? 2 : 18),
      attack,
      defense,
    })
  }

  scored.sort((a, b) => b.score - a.score)

  // In chill mode, occasionally pick the 2nd-best non-lethal move so games stay relaxed and winnable
  let chosen = scored[0]
  if (
    difficulty === 'chill' &&
    scored.length >= 2 &&
    chosen.attack < 100_000 &&
    chosen.defense < 100_000 &&
    rng() < 0.28
  ) {
    chosen = scored[1]
  }

  return {
    index: chosen.idx,
    playerThreat: maxPlayerThreat >= 1_800,
  }
}

/* ============================================================================
 * 2. Tic-Tac-Toe (井字棋 · 3×3)
 * ============================================================================ */

const TTT_LINES: ReadonlyArray<readonly [number, number, number]> = [
  [0, 1, 2],
  [3, 4, 5],
  [6, 7, 8],
  [0, 3, 6],
  [1, 4, 7],
  [2, 5, 8],
  [0, 4, 8],
  [2, 4, 6],
]

export function createTicTacToeBoard(): StoneOwner[] {
  return Array<StoneOwner>(9).fill(0)
}

export function checkTicTacToeResult(board: readonly StoneOwner[]): {
  outcome: GameOutcome
  winCells: number[]
} {
  for (const [a, b, c] of TTT_LINES) {
    if (board[a] !== 0 && board[a] === board[b] && board[a] === board[c]) {
      return {
        outcome: board[a] === 1 ? 'player' : 'bot',
        winCells: [a, b, c],
      }
    }
  }
  if (board.every((cell) => cell !== 0)) {
    return { outcome: 'draw', winCells: [] }
  }
  return { outcome: 'playing', winCells: [] }
}

function tttMinimax(board: StoneOwner[], isBotTurn: boolean, depth: number): number {
  const { outcome } = checkTicTacToeResult(board)
  if (outcome === 'bot') return 10 - depth
  if (outcome === 'player') return depth - 10
  if (outcome === 'draw') return 0

  if (isBotTurn) {
    let best = -Infinity
    for (let i = 0; i < 9; i += 1) {
      if (board[i] !== 0) continue
      board[i] = 2
      best = Math.max(best, tttMinimax(board, false, depth + 1))
      board[i] = 0
    }
    return best
  }

  let best = Infinity
  for (let i = 0; i < 9; i += 1) {
    if (board[i] !== 0) continue
    board[i] = 1
    best = Math.min(best, tttMinimax(board, true, depth + 1))
    board[i] = 0
  }
  return best
}

export function pickTicTacToeMove(
  board: readonly StoneOwner[],
  difficulty: ArcadeDifficulty,
  rng: () => number = Math.random,
): { index: number; playerThreat: boolean } {
  const copy = [...board]
  const emptyIndices = copy.map((v, i) => (v === 0 ? i : -1)).filter((i) => i >= 0)
  if (emptyIndices.length === 0) return { index: -1, playerThreat: false }

  // Detect if player has an immediate winning threat
  let playerWinMove = -1
  let botWinMove = -1
  for (const idx of emptyIndices) {
    copy[idx] = 2
    if (checkTicTacToeResult(copy).outcome === 'bot') botWinMove = idx
    copy[idx] = 1
    if (checkTicTacToeResult(copy).outcome === 'player') playerWinMove = idx
    copy[idx] = 0
  }

  if (botWinMove >= 0) return { index: botWinMove, playerThreat: false }
  if (difficulty === 'serious' && playerWinMove >= 0) {
    return { index: playerWinMove, playerThreat: true }
  }

  // Chill mode plays playfully ~42% of the time (still usually blocks obvious wins)
  if (difficulty === 'chill') {
    if (playerWinMove >= 0 && rng() < 0.72) {
      return { index: playerWinMove, playerThreat: true }
    }
    if (rng() < 0.45) {
      const randomIdx = emptyIndices[Math.floor(rng() * emptyIndices.length)]
      return { index: randomIdx, playerThreat: playerWinMove >= 0 }
    }
  }

  let bestScore = -Infinity
  let bestMoves: number[] = []
  for (const idx of emptyIndices) {
    copy[idx] = 2
    const score = tttMinimax(copy, false, 0)
    copy[idx] = 0
    if (score > bestScore) {
      bestScore = score
      bestMoves = [idx]
    } else if (score === bestScore) {
      bestMoves.push(idx)
    }
  }

  const pick = bestMoves[Math.floor(rng() * bestMoves.length)]
  return { index: pick, playerThreat: playerWinMove >= 0 }
}

/* ============================================================================
 * 3. Connect Four (四子棋 · 7列 × 6行)
 * ============================================================================ */

export const C4_COLS = 7
export const C4_ROWS = 6

export function createConnectFourBoard(): StoneOwner[] {
  return Array<StoneOwner>(C4_COLS * C4_ROWS).fill(0)
}

export function findConnectFourDropRow(board: readonly StoneOwner[], col: number): number {
  if (col < 0 || col >= C4_COLS) return -1
  for (let r = C4_ROWS - 1; r >= 0; r -= 1) {
    if (board[r * C4_COLS + col] === 0) return r
  }
  return -1
}

export function checkConnectFourResult(board: readonly StoneOwner[]): {
  outcome: GameOutcome
  winCells: number[]
} {
  for (let r = 0; r < C4_ROWS; r += 1) {
    for (let c = 0; c < C4_COLS; c += 1) {
      const owner = board[r * C4_COLS + c]
      if (owner === 0) continue
      for (const [dr, dc] of DIRS_4) {
        const line = [r * C4_COLS + c]
        for (let k = 1; k < 4; k += 1) {
          const nr = r + dr * k
          const nc = c + dc * k
          if (
            nr < 0 ||
            nr >= C4_ROWS ||
            nc < 0 ||
            nc >= C4_COLS ||
            board[nr * C4_COLS + nc] !== owner
          ) {
            break
          }
          line.push(nr * C4_COLS + nc)
        }
        if (line.length === 4) {
          return { outcome: owner === 1 ? 'player' : 'bot', winCells: line }
        }
      }
    }
  }
  if (board.every((cell) => cell !== 0)) {
    return { outcome: 'draw', winCells: [] }
  }
  return { outcome: 'playing', winCells: [] }
}

function scoreC4Window(a: StoneOwner, b: StoneOwner, c: StoneOwner, d: StoneOwner): number {
  let bot = 0
  let player = 0
  for (const cell of [a, b, c, d]) {
    if (cell === 2) bot += 1
    else if (cell === 1) player += 1
  }
  if (bot > 0 && player > 0) return 0
  if (bot === 4) return 10_000
  if (bot === 3) return 45
  if (bot === 2) return 8
  if (player === 4) return -10_000
  if (player === 3) return -52
  if (player === 2) return -9
  return 0
}

function evaluateConnectFourBoard(board: readonly StoneOwner[]): number {
  let score = 0
  // Center column strategic bonus
  const centerCol = Math.floor(C4_COLS / 2)
  for (let r = 0; r < C4_ROWS; r += 1) {
    const v = board[r * C4_COLS + centerCol]
    if (v === 2) score += 6
    else if (v === 1) score -= 5
  }

  for (let r = 0; r < C4_ROWS; r += 1) {
    for (let c = 0; c < C4_COLS; c += 1) {
      if (c + 3 < C4_COLS) {
        score += scoreC4Window(
          board[r * C4_COLS + c],
          board[r * C4_COLS + c + 1],
          board[r * C4_COLS + c + 2],
          board[r * C4_COLS + c + 3],
        )
      }
      if (r + 3 < C4_ROWS) {
        score += scoreC4Window(
          board[r * C4_COLS + c],
          board[(r + 1) * C4_COLS + c],
          board[(r + 2) * C4_COLS + c],
          board[(r + 3) * C4_COLS + c],
        )
      }
      if (r + 3 < C4_ROWS && c + 3 < C4_COLS) {
        score += scoreC4Window(
          board[r * C4_COLS + c],
          board[(r + 1) * C4_COLS + c + 1],
          board[(r + 2) * C4_COLS + c + 2],
          board[(r + 3) * C4_COLS + c + 3],
        )
      }
      if (r + 3 < C4_ROWS && c - 3 >= 0) {
        score += scoreC4Window(
          board[r * C4_COLS + c],
          board[(r + 1) * C4_COLS + c - 1],
          board[(r + 2) * C4_COLS + c - 2],
          board[(r + 3) * C4_COLS + c - 3],
        )
      }
    }
  }
  return score
}

const C4_COL_ORDER = [3, 2, 4, 1, 5, 0, 6]

function c4Minimax(
  board: StoneOwner[],
  depth: number,
  alpha: number,
  beta: number,
  isBotTurn: boolean,
): number {
  const { outcome } = checkConnectFourResult(board)
  if (outcome === 'bot') return 100_000 + depth
  if (outcome === 'player') return -100_000 - depth
  if (outcome === 'draw') return 0
  if (depth === 0) return evaluateConnectFourBoard(board)

  let a = alpha
  let b = beta

  if (isBotTurn) {
    let best = -Infinity
    for (const col of C4_COL_ORDER) {
      const row = findConnectFourDropRow(board, col)
      if (row < 0) continue
      board[row * C4_COLS + col] = 2
      best = Math.max(best, c4Minimax(board, depth - 1, a, b, false))
      board[row * C4_COLS + col] = 0
      a = Math.max(a, best)
      if (a >= b) break
    }
    return best
  }

  let best = Infinity
  for (const col of C4_COL_ORDER) {
    const row = findConnectFourDropRow(board, col)
    if (row < 0) continue
    board[row * C4_COLS + col] = 1
    best = Math.min(best, c4Minimax(board, depth - 1, a, b, true))
    board[row * C4_COLS + col] = 0
    b = Math.min(b, best)
    if (a >= b) break
  }
  return best
}

export function pickConnectFourMove(
  board: readonly StoneOwner[],
  difficulty: ArcadeDifficulty,
  rng: () => number = Math.random,
): { col: number; row: number; playerThreat: boolean } {
  const copy = [...board]
  const validCols = C4_COL_ORDER.filter((col) => findConnectFourDropRow(copy, col) >= 0)
  if (validCols.length === 0) return { col: -1, row: -1, playerThreat: false }

  let botWinCol = -1
  let playerWinCol = -1
  for (const col of validCols) {
    const row = findConnectFourDropRow(copy, col)
    copy[row * C4_COLS + col] = 2
    if (checkConnectFourResult(copy).outcome === 'bot') botWinCol = col
    copy[row * C4_COLS + col] = 1
    if (checkConnectFourResult(copy).outcome === 'player') playerWinCol = col
    copy[row * C4_COLS + col] = 0
  }

  if (botWinCol >= 0) {
    return { col: botWinCol, row: findConnectFourDropRow(copy, botWinCol), playerThreat: false }
  }
  if (playerWinCol >= 0 && (difficulty === 'serious' || rng() < 0.85)) {
    return { col: playerWinCol, row: findConnectFourDropRow(copy, playerWinCol), playerThreat: true }
  }

  const searchDepth = difficulty === 'serious' ? 4 : 2
  const scored: Array<{ col: number; score: number }> = []
  for (const col of validCols) {
    const row = findConnectFourDropRow(copy, col)
    copy[row * C4_COLS + col] = 2
    const val = c4Minimax(copy, searchDepth - 1, -Infinity, Infinity, false)
    copy[row * C4_COLS + col] = 0
    scored.push({ col, score: val + rng() * (difficulty === 'serious' ? 1.5 : 14) })
  }

  scored.sort((a, b) => b.score - a.score)
  const chosenCol =
    difficulty === 'chill' && scored.length >= 2 && rng() < 0.28 ? scored[1].col : scored[0].col
  return {
    col: chosenCol,
    row: findConnectFourDropRow(copy, chosenCol),
    playerThreat: playerWinCol >= 0,
  }
}

/* ============================================================================
 * 4. Rock-Paper-Scissors (猜拳 · 三局两胜)
 * ============================================================================ */

export type RpsChoice = 'rock' | 'scissors' | 'paper'

export const RPS_CHOICES: ReadonlyArray<{ id: RpsChoice; label: string; emoji: string }> = [
  { id: 'rock', label: '石头', emoji: '✊' },
  { id: 'scissors', label: '剪刀', emoji: '✌️' },
  { id: 'paper', label: '布', emoji: '🖐️' },
]

export function judgeRpsRound(player: RpsChoice, bot: RpsChoice): 'player' | 'bot' | 'draw' {
  if (player === bot) return 'draw'
  if (
    (player === 'rock' && bot === 'scissors') ||
    (player === 'scissors' && bot === 'paper') ||
    (player === 'paper' && bot === 'rock')
  ) {
    return 'player'
  }
  return 'bot'
}

function counterOf(choice: RpsChoice): RpsChoice {
  if (choice === 'rock') return 'paper'
  if (choice === 'scissors') return 'rock'
  return 'scissors'
}

export function pickRpsBotChoice(
  playerHistory: readonly RpsChoice[],
  difficulty: ArcadeDifficulty,
  rng: () => number = Math.random,
): RpsChoice {
  const all: RpsChoice[] = ['rock', 'scissors', 'paper']
  // Serious mode mildly counters repeated player habits (~35% chance) while staying fair
  if (difficulty === 'serious' && playerHistory.length >= 2) {
    const last = playerHistory[playerHistory.length - 1]
    const prev = playerHistory[playerHistory.length - 2]
    if (last === prev && rng() < 0.4) {
      return counterOf(last)
    }
  }
  return all[Math.floor(rng() * all.length)]
}
