import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import { IconArrowBackUp, IconPin, IconPinnedOff, IconRefresh, IconX } from '@tabler/icons-react'
import type { CollabState } from '../../domain/agentCollabModel'
import type { RobotModelKind } from './AgentCollabStage'
import { Live2DMascotRig } from './Live2DMascotRig'
import {
  ARCADE_GAMES,
  C4_COLS,
  GOMOKU_SIZE,
  GOMOKU_STAR_POINTS,
  RPS_CHOICES,
  checkConnectFourResult,
  checkGomokuResult,
  checkTicTacToeResult,
  createConnectFourBoard,
  createGomokuBoard,
  createTicTacToeBoard,
  findConnectFourDropRow,
  judgeRpsRound,
  pickConnectFourMove,
  pickGomokuMove,
  pickRpsBotChoice,
  pickTicTacToeMove,
  readArcadeScoreboard,
  writeArcadeScoreboard,
  type ArcadeDifficulty,
  type ArcadeGameId,
  type ArcadeScoreboard,
  type GameOutcome,
  type RpsChoice,
  type StoneOwner,
} from './botArcadeGames'
import './botArcadeModal.css'

export interface BotArcadeModalProps {
  botName: string
  botAgentLabel: string
  botState: CollabState
  modelKind: RobotModelKind
  onClose: () => void
}

type BotReaction = 'ready' | 'thinking' | 'threat' | 'botWin' | 'playerWin' | 'draw'

const REACTION_LINES: Record<BotReaction, readonly string[]> = {
  ready: [
    '移开鼠标就藏边，放心来一盘',
    '后台我盯着，你先落子～',
    '先手归你，放马过来',
  ],
  thinking: [
    '让我算算这一步…',
    '有点东西，我想想怎么拆招…',
    '分配 0.1% 算力思考中…',
  ],
  threat: [
    '差点被你偷家，赶紧堵上！',
    '这步不拦要寄了！',
    '有点狠啊，先防一手！',
  ],
  botWin: [
    '承让承让，这局算我请喝咖啡',
    '小胜一局，再来一盘？',
    '看来我下棋比写代码还稳',
  ],
  playerWin: [
    '高手！我回去多刷两套棋谱',
    '甘拜下风，下局我要认真了',
    '太强了，再赏一局翻盘机会？',
  ],
  draw: [
    '棋逢对手，再来一局？',
    '平局！咱俩势均力敌',
  ],
}

function pickLine(kind: BotReaction, seed: number): string {
  const pool = REACTION_LINES[kind]
  return pool[Math.abs(seed) % pool.length]
}

function reactionToSprite(reaction: BotReaction): 'working' | 'idle' | 'approval' | 'happy' {
  if (reaction === 'thinking') return 'working'
  if (reaction === 'botWin') return 'happy'
  if (reaction === 'threat' || reaction === 'playerWin') return 'approval'
  return 'idle'
}

function rpsEmoji(choice: RpsChoice | null): string {
  if (!choice) return '❔'
  return RPS_CHOICES.find((c) => c.id === choice)?.emoji ?? '❔'
}

export function BotArcadeModal({
  botName,
  botAgentLabel,
  botState,
  modelKind,
  onClose,
}: BotArcadeModalProps) {
  const titleId = useId()
  const dialogRef = useRef<HTMLDialogElement | null>(null)
  const dockRef = useRef<HTMLDivElement | null>(null)
  const onCloseRef = useRef(onClose)
  onCloseRef.current = onClose
  const botTimerRef = useRef<number | null>(null)
  const hideTimerRef = useRef<number | null>(null)

  const [gameId, setGameId] = useState<ArcadeGameId>('gomoku')
  const [difficulty, setDifficulty] = useState<ArcadeDifficulty>('chill')
  const [scores, setScores] = useState<ArcadeScoreboard>(readArcadeScoreboard)
  const [botThinking, setBotThinking] = useState(false)
  const [reaction, setReaction] = useState<BotReaction>('ready')
  const [lineSeed, setLineSeed] = useState(0)

  // Stealth edge auto-hide state: opens visible, auto-tucks ONLY when pointer is outside
  const [tucked, setTucked] = useState(false)
  const [pinned, setPinned] = useState(false)
  const pointerInsideRef = useRef(false)
  const pinnedRef = useRef(false)
  pinnedRef.current = pinned

  // 1. Gomoku state
  const [gomokuBoard, setGomokuBoard] = useState<StoneOwner[]>(createGomokuBoard)
  const [gomokuHistory, setGomokuHistory] = useState<number[]>([])
  const [gomokuOutcome, setGomokuOutcome] = useState<GameOutcome>('playing')
  const [gomokuWinCells, setGomokuWinCells] = useState<number[]>([])

  // 2. Tic-Tac-Toe state
  const [tttBoard, setTttBoard] = useState<StoneOwner[]>(createTicTacToeBoard)
  const [tttOutcome, setTttOutcome] = useState<GameOutcome>('playing')
  const [tttWinCells, setTttWinCells] = useState<number[]>([])

  // 3. Connect Four state
  const [c4Board, setC4Board] = useState<StoneOwner[]>(createConnectFourBoard)
  const [c4History, setC4History] = useState<number[]>([])
  const [c4Outcome, setC4Outcome] = useState<GameOutcome>('playing')
  const [c4WinCells, setC4WinCells] = useState<number[]>([])
  const [c4HoverCol, setC4HoverCol] = useState<number | null>(null)

  // 4. RPS (BO3) state
  const [rpsPlayerPts, setRpsPlayerPts] = useState(0)
  const [rpsBotPts, setRpsBotPts] = useState(0)
  const [rpsLastPlayer, setRpsLastPlayer] = useState<RpsChoice | null>(null)
  const [rpsLastBot, setRpsLastBot] = useState<RpsChoice | null>(null)
  const [rpsRoundNote, setRpsRoundNote] = useState('出招吧，三局两胜')
  const [rpsHistory, setRpsHistory] = useState<RpsChoice[]>([])
  const [rpsOutcome, setRpsOutcome] = useState<GameOutcome>('playing')

  const clearBotTimer = useCallback(() => {
    if (botTimerRef.current !== null) {
      window.clearTimeout(botTimerRef.current)
      botTimerRef.current = null
    }
    setBotThinking(false)
  }, [])

  const clearHideTimer = useCallback(() => {
    if (hideTimerRef.current !== null) {
      window.clearTimeout(hideTimerRef.current)
      hideTimerRef.current = null
    }
  }, [])

  const scheduleTuck = useCallback(
    (delayMs: number) => {
      clearHideTimer()
      if (pinnedRef.current || pointerInsideRef.current) return
      hideTimerRef.current = window.setTimeout(() => {
        hideTimerRef.current = null
        if (!pinnedRef.current && !pointerInsideRef.current) {
          setTucked(true)
        }
      }, delayMs)
    },
    [clearHideTimer],
  )

  const handleDockMouseEnter = useCallback(() => {
    pointerInsideRef.current = true
    clearHideTimer()
    setTucked(false)
  }, [clearHideTimer])

  const handleDockMouseLeave = useCallback(() => {
    pointerInsideRef.current = false
    scheduleTuck(160)
  }, [scheduleTuck])

  const handleTogglePin = useCallback(() => {
    setPinned((prev) => {
      const next = !prev
      pinnedRef.current = next
      if (next) {
        clearHideTimer()
        setTucked(false)
      }
      return next
    })
  }, [clearHideTimer])

  // Open non-modal native <dialog> via show() ONCE on mount so toggling pin never closes it
  useEffect(() => {
    const dialog = dialogRef.current
    if (!dialog) return

    if (!dialog.open) {
      if (typeof dialog.show === 'function') {
        dialog.show()
      } else {
        dialog.setAttribute('open', '')
      }
    }

    const handleNativeClose = () => {
      dialog.returnValue = ''
      clearBotTimer()
      clearHideTimer()
      onCloseRef.current()
    }
    dialog.addEventListener('close', handleNativeClose)

    // Brief initial grace so user can move cursor from a clicked bot down to the corner dock
    scheduleTuck(2400)

    return () => {
      dialog.removeEventListener('close', handleNativeClose)
      clearBotTimer()
      clearHideTimer()
      if (dialog.open && typeof dialog.close === 'function') {
        dialog.close()
      }
    }
  }, [clearBotTimer, clearHideTimer, scheduleTuck])

  const requestClose = useCallback(() => {
    const dialog = dialogRef.current
    clearBotTimer()
    clearHideTimer()
    if (dialog && dialog.open && typeof dialog.close === 'function') {
      dialog.close()
    } else {
      onCloseRef.current()
    }
  }, [clearBotTimer, clearHideTimer])

  const recordOutcome = useCallback((id: ArcadeGameId, outcome: Exclude<GameOutcome, 'playing'>) => {
    setScores((prev) => {
      const cur = prev[id]
      const next: ArcadeScoreboard = {
        ...prev,
        [id]: {
          wins: cur.wins + (outcome === 'player' ? 1 : 0),
          losses: cur.losses + (outcome === 'bot' ? 1 : 0),
          draws: cur.draws + (outcome === 'draw' ? 1 : 0),
        },
      }
      writeArcadeScoreboard(next)
      return next
    })
    setReaction(outcome === 'player' ? 'playerWin' : outcome === 'bot' ? 'botWin' : 'draw')
    setLineSeed((s) => s + 1)
  }, [])

  const resetCurrentGame = useCallback(
    (targetGame: ArcadeGameId = gameId) => {
      clearBotTimer()
      setReaction('ready')
      setLineSeed((s) => s + 1)
      if (targetGame === 'gomoku') {
        setGomokuBoard(createGomokuBoard())
        setGomokuHistory([])
        setGomokuOutcome('playing')
        setGomokuWinCells([])
      } else if (targetGame === 'tictactoe') {
        setTttBoard(createTicTacToeBoard())
        setTttOutcome('playing')
        setTttWinCells([])
      } else if (targetGame === 'connect4') {
        setC4Board(createConnectFourBoard())
        setC4History([])
        setC4Outcome('playing')
        setC4WinCells([])
      } else {
        setRpsPlayerPts(0)
        setRpsBotPts(0)
        setRpsLastPlayer(null)
        setRpsLastBot(null)
        setRpsRoundNote('出招吧，三局两胜')
        setRpsHistory([])
        setRpsOutcome('playing')
      }
    },
    [clearBotTimer, gameId],
  )

  const handleSwitchGame = useCallback(
    (nextId: ArcadeGameId) => {
      if (nextId === gameId) return
      clearBotTimer()
      setGameId(nextId)
      setReaction('ready')
      setLineSeed((s) => s + 1)
    },
    [clearBotTimer, gameId],
  )

  // --- 1. Gomoku Turn ---
  const handleGomokuClick = useCallback(
    (idx: number) => {
      if (botThinking || gomokuOutcome !== 'playing' || gomokuBoard[idx] !== 0) return
      const nextBoard = [...gomokuBoard]
      nextBoard[idx] = 1
      const nextHistory = [...gomokuHistory, idx]
      setGomokuBoard(nextBoard)
      setGomokuHistory(nextHistory)

      const playerRes = checkGomokuResult(nextBoard)
      if (playerRes.outcome !== 'playing') {
        setGomokuOutcome(playerRes.outcome)
        setGomokuWinCells(playerRes.winCells)
        recordOutcome('gomoku', playerRes.outcome)
        return
      }

      setBotThinking(true)
      setReaction('thinking')
      setLineSeed((s) => s + 1)
      botTimerRef.current = window.setTimeout(() => {
        botTimerRef.current = null
        const move = pickGomokuMove(nextBoard, difficulty)
        if (move.index < 0) {
          setBotThinking(false)
          return
        }
        const afterBot = [...nextBoard]
        afterBot[move.index] = 2
        setGomokuBoard(afterBot)
        setGomokuHistory([...nextHistory, move.index])
        setBotThinking(false)

        const botRes = checkGomokuResult(afterBot)
        if (botRes.outcome !== 'playing') {
          setGomokuOutcome(botRes.outcome)
          setGomokuWinCells(botRes.winCells)
          recordOutcome('gomoku', botRes.outcome)
        } else {
          setReaction(move.playerThreat ? 'threat' : 'ready')
          setLineSeed((s) => s + 1)
        }
      }, 260)
    },
    [botThinking, difficulty, gomokuBoard, gomokuHistory, gomokuOutcome, recordOutcome],
  )

  const handleGomokuUndo = useCallback(() => {
    if (botThinking || gomokuOutcome !== 'playing' || gomokuHistory.length < 2) return
    const nextHistory = gomokuHistory.slice(0, -2)
    const nextBoard = [...gomokuBoard]
    nextBoard[gomokuHistory[gomokuHistory.length - 1]] = 0
    nextBoard[gomokuHistory[gomokuHistory.length - 2]] = 0
    setGomokuBoard(nextBoard)
    setGomokuHistory(nextHistory)
    setReaction('ready')
  }, [botThinking, gomokuBoard, gomokuHistory, gomokuOutcome])

  // --- 2. Tic-Tac-Toe Turn ---
  const handleTttClick = useCallback(
    (idx: number) => {
      if (botThinking || tttOutcome !== 'playing' || tttBoard[idx] !== 0) return
      const nextBoard = [...tttBoard]
      nextBoard[idx] = 1
      setTttBoard(nextBoard)

      const playerRes = checkTicTacToeResult(nextBoard)
      if (playerRes.outcome !== 'playing') {
        setTttOutcome(playerRes.outcome)
        setTttWinCells(playerRes.winCells)
        recordOutcome('tictactoe', playerRes.outcome)
        return
      }

      setBotThinking(true)
      setReaction('thinking')
      setLineSeed((s) => s + 1)
      botTimerRef.current = window.setTimeout(() => {
        botTimerRef.current = null
        const move = pickTicTacToeMove(nextBoard, difficulty)
        if (move.index < 0) {
          setBotThinking(false)
          return
        }
        const afterBot = [...nextBoard]
        afterBot[move.index] = 2
        setTttBoard(afterBot)
        setBotThinking(false)

        const botRes = checkTicTacToeResult(afterBot)
        if (botRes.outcome !== 'playing') {
          setTttOutcome(botRes.outcome)
          setTttWinCells(botRes.winCells)
          recordOutcome('tictactoe', botRes.outcome)
        } else {
          setReaction(move.playerThreat ? 'threat' : 'ready')
          setLineSeed((s) => s + 1)
        }
      }, 220)
    },
    [botThinking, difficulty, recordOutcome, tttBoard, tttOutcome],
  )

  // --- 3. Connect Four Turn ---
  const handleC4Drop = useCallback(
    (col: number) => {
      if (botThinking || c4Outcome !== 'playing') return
      const dropRow = findConnectFourDropRow(c4Board, col)
      if (dropRow < 0) return

      const idx = dropRow * C4_COLS + col
      const nextBoard = [...c4Board]
      nextBoard[idx] = 1
      const nextHistory = [...c4History, idx]
      setC4Board(nextBoard)
      setC4History(nextHistory)

      const playerRes = checkConnectFourResult(nextBoard)
      if (playerRes.outcome !== 'playing') {
        setC4Outcome(playerRes.outcome)
        setC4WinCells(playerRes.winCells)
        recordOutcome('connect4', playerRes.outcome)
        return
      }

      setBotThinking(true)
      setReaction('thinking')
      setLineSeed((s) => s + 1)
      botTimerRef.current = window.setTimeout(() => {
        botTimerRef.current = null
        const move = pickConnectFourMove(nextBoard, difficulty)
        if (move.col < 0 || move.row < 0) {
          setBotThinking(false)
          return
        }
        const botIdx = move.row * C4_COLS + move.col
        const afterBot = [...nextBoard]
        afterBot[botIdx] = 2
        setC4Board(afterBot)
        setC4History([...nextHistory, botIdx])
        setBotThinking(false)

        const botRes = checkConnectFourResult(afterBot)
        if (botRes.outcome !== 'playing') {
          setC4Outcome(botRes.outcome)
          setC4WinCells(botRes.winCells)
          recordOutcome('connect4', botRes.outcome)
        } else {
          setReaction(move.playerThreat ? 'threat' : 'ready')
          setLineSeed((s) => s + 1)
        }
      }, 260)
    },
    [botThinking, c4Board, c4History, c4Outcome, difficulty, recordOutcome],
  )

  const handleC4Undo = useCallback(() => {
    if (botThinking || c4Outcome !== 'playing' || c4History.length < 2) return
    const nextHistory = c4History.slice(0, -2)
    const nextBoard = [...c4Board]
    nextBoard[c4History[c4History.length - 1]] = 0
    nextBoard[c4History[c4History.length - 2]] = 0
    setC4Board(nextBoard)
    setC4History(nextHistory)
    setReaction('ready')
  }, [botThinking, c4Board, c4History, c4Outcome])

  // --- 4. Rock-Paper-Scissors Turn ---
  const handleRpsPick = useCallback(
    (choice: RpsChoice) => {
      if (rpsOutcome !== 'playing') return
      const botPick = pickRpsBotChoice(rpsHistory, difficulty)
      const roundRes = judgeRpsRound(choice, botPick)
      const nextPlayerPts = rpsPlayerPts + (roundRes === 'player' ? 1 : 0)
      const nextBotPts = rpsBotPts + (roundRes === 'bot' ? 1 : 0)

      setRpsLastPlayer(choice)
      setRpsLastBot(botPick)
      setRpsHistory((prev) => [...prev, choice])
      setRpsPlayerPts(nextPlayerPts)
      setRpsBotPts(nextBotPts)

      if (nextPlayerPts >= 2) {
        setRpsOutcome('player')
        setRpsRoundNote('2 胜到手，你赢了')
        recordOutcome('rps', 'player')
      } else if (nextBotPts >= 2) {
        setRpsOutcome('bot')
        setRpsRoundNote(`${botName} 先拿 2 胜`)
        recordOutcome('rps', 'bot')
      } else if (roundRes === 'player') {
        setRpsRoundNote('这一拳你赢了')
        setReaction('threat')
        setLineSeed((s) => s + 1)
      } else if (roundRes === 'bot') {
        setRpsRoundNote(`${botName} 得 1 分`)
        setReaction('ready')
        setLineSeed((s) => s + 1)
      } else {
        setRpsRoundNote('平手，再来一拳')
        setReaction('draw')
        setLineSeed((s) => s + 1)
      }
    },
    [botName, difficulty, recordOutcome, rpsBotPts, rpsHistory, rpsOutcome, rpsPlayerPts],
  )

  const currentOutcome: GameOutcome =
    gameId === 'gomoku'
      ? gomokuOutcome
      : gameId === 'tictactoe'
        ? tttOutcome
        : gameId === 'connect4'
          ? c4Outcome
          : rpsOutcome

  const currentMeta = useMemo(
    () => ARCADE_GAMES.find((g) => g.id === gameId) ?? ARCADE_GAMES[0],
    [gameId],
  )
  const currentScore = scores[gameId]
  const banterText = pickLine(reaction, lineSeed)

  const turnPillText =
    currentOutcome === 'player'
      ? '你赢了'
      : currentOutcome === 'bot'
        ? 'Bot 胜'
        : currentOutcome === 'draw'
          ? '平局'
          : botThinking
            ? '思考中…'
            : '轮到你'

  const canUndo =
    !botThinking &&
    currentOutcome === 'playing' &&
    ((gameId === 'gomoku' && gomokuHistory.length >= 2) ||
      (gameId === 'connect4' && c4History.length >= 2))

  const lastGomokuIdx = gomokuHistory.length > 0 ? gomokuHistory[gomokuHistory.length - 1] : -1
  const gomokuWinSet = useMemo(() => new Set(gomokuWinCells), [gomokuWinCells])
  const tttWinSet = useMemo(() => new Set(tttWinCells), [tttWinCells])
  const lastC4Idx = c4History.length > 0 ? c4History[c4History.length - 1] : -1
  const c4WinSet = useMemo(() => new Set(c4WinCells), [c4WinCells])

  return (
    <div
      ref={dockRef}
      className="bot-arcade-dock"
      data-tucked={tucked ? 'true' : 'false'}
      onMouseEnter={handleDockMouseEnter}
      onMouseLeave={handleDockMouseLeave}
      onPointerDown={() => {
        pointerInsideRef.current = true
        clearHideTimer()
        setTucked(false)
      }}
      onFocus={() => {
        clearHideTimer()
        setTucked(false)
      }}
      onBlur={(e) => {
        // Never tuck while the pointer is still inside (e.g., when a clicked board cell becomes disabled!)
        if (pointerInsideRef.current) return
        if (!dockRef.current?.contains(e.relatedTarget as Node | null)) {
          scheduleTuck(180)
        }
      }}
    >
      {/* Subtle vertical handle flush to right edge when tucked */}
      <button
        type="button"
        className="bot-arcade-edge-handle"
        aria-label="展开对弈面板"
        title="移入或点击展开对弈"
        onClick={() => {
          clearHideTimer()
          setTucked(false)
        }}
      >
        <span className="bot-arcade-edge-dot" data-ready={!botThinking ? 'true' : 'false'} aria-hidden="true" />
        <span className="bot-arcade-edge-grip" aria-hidden="true" />
      </button>

      {/* Non-modal native <dialog>: floats discreetly in bottom-right without blocking chat */}
      <dialog ref={dialogRef} className="bot-arcade-dialog" aria-labelledby={titleId}>
        <header className="bot-arcade-head">
          <div className="bot-arcade-opponent">
            <div className="bot-arcade-avatar is-live2d">
              <Live2DMascotRig
                characterId={modelKind}
                spriteState={reactionToSprite(reaction)}
                bubbleText={banterText}
                framing="bust"
                impulseKey={lineSeed}
              />
            </div>
            <div className="bot-arcade-meta">
              <div className="bot-arcade-title-row">
                <h2 id={titleId} className="bot-arcade-title">
                  {botName}
                </h2>
                <span
                  className="bot-arcade-work-dot"
                  data-idle={botState !== 'working' ? 'true' : 'false'}
                  title={`${botAgentLabel}：${botState === 'working' ? '后台干活中' : botState === 'approval' ? '等待审批' : '空闲'}`}
                />
              </div>
              <p className="bot-arcade-banter">{banterText}</p>
            </div>
          </div>

          <div className="bot-arcade-head-controls">
            <div className="bot-arcade-diff-switch" role="group" aria-label="AI 难度">
              <button
                type="button"
                className="bot-arcade-diff-btn"
                aria-pressed={difficulty === 'chill'}
                onClick={() => setDifficulty('chill')}
              >
                简单
              </button>
              <button
                type="button"
                className="bot-arcade-diff-btn"
                aria-pressed={difficulty === 'serious'}
                onClick={() => setDifficulty('serious')}
              >
                困难
              </button>
            </div>
            <button
              type="button"
              className="bot-arcade-icon-btn"
              aria-pressed={pinned}
              aria-label={pinned ? '恢复移开自动藏边' : '固定不自动藏边'}
              title={pinned ? '已固定（点击恢复鼠标移开自动藏边）' : '默认移开自动藏边（点击固定）'}
              onClick={handleTogglePin}
            >
              {pinned ? <IconPinnedOff size={13} aria-hidden="true" /> : <IconPin size={13} aria-hidden="true" />}
            </button>
            <button
              type="button"
              className="bot-arcade-icon-btn"
              onClick={requestClose}
              aria-label="关闭对弈面板"
              title="关闭"
            >
              <IconX size={13} aria-hidden="true" />
            </button>
          </div>
        </header>

        <nav className="bot-arcade-tabs" role="tablist" aria-label="选择小游戏">
          {ARCADE_GAMES.map((g) => (
            <button
              key={g.id}
              type="button"
              role="tab"
              aria-selected={gameId === g.id}
              className="bot-arcade-tab"
              onClick={() => handleSwitchGame(g.id)}
            >
              {g.label}
            </button>
          ))}
        </nav>

        <div className="bot-arcade-body">
          <div className="bot-arcade-status-bar">
            <span className="bot-arcade-turn-pill" data-outcome={currentOutcome}>
              {turnPillText}
            </span>
            <span className="bot-arcade-hint">{currentMeta.shortHint}</span>
          </div>

          {/* 1. Gomoku */}
          {gameId === 'gomoku' && (
            <div className="gomoku-board-frame">
              <div className="gomoku-grid" role="grid" aria-label="五子棋棋盘">
                {gomokuBoard.map((cell, idx) => {
                  const r = Math.floor(idx / GOMOKU_SIZE)
                  const c = idx % GOMOKU_SIZE
                  const isStar = GOMOKU_STAR_POINTS.has(idx)
                  const disabled = botThinking || gomokuOutcome !== 'playing' || cell !== 0
                  return (
                    <button
                      key={idx}
                      type="button"
                      className="gomoku-cell"
                      data-edge-left={c === 0 ? 'true' : undefined}
                      data-edge-right={c === GOMOKU_SIZE - 1 ? 'true' : undefined}
                      data-edge-top={r === 0 ? 'true' : undefined}
                      data-edge-bottom={r === GOMOKU_SIZE - 1 ? 'true' : undefined}
                      disabled={disabled}
                      aria-label={`五子棋第 ${r + 1} 行第 ${c + 1} 列${cell === 1 ? ' 黑子' : cell === 2 ? ' 白子' : ''}`}
                      onClick={() => handleGomokuClick(idx)}
                    >
                      {isStar && cell === 0 && <span className="gomoku-star" aria-hidden="true" />}
                      {cell === 0 && !disabled && <span className="gomoku-hover-ring" aria-hidden="true" />}
                      {cell !== 0 && (
                        <span
                          className={`gomoku-stone ${cell === 1 ? 'is-player' : 'is-bot'}${idx === lastGomokuIdx ? ' is-last' : ''}${gomokuWinSet.has(idx) ? ' is-win' : ''}`}
                          aria-hidden="true"
                        />
                      )}
                    </button>
                  )
                })}
              </div>
            </div>
          )}

          {/* 2. Tic-Tac-Toe */}
          {gameId === 'tictactoe' && (
            <div className="ttt-grid" role="grid" aria-label="井字棋棋盘">
              {tttBoard.map((cell, idx) => {
                const r = Math.floor(idx / 3)
                const c = idx % 3
                const disabled = botThinking || tttOutcome !== 'playing' || cell !== 0
                return (
                  <button
                    key={idx}
                    type="button"
                    className={`ttt-cell${cell === 1 ? ' is-player' : cell === 2 ? ' is-bot' : ''}${tttWinSet.has(idx) ? ' is-win' : ''}`}
                    disabled={disabled}
                    aria-label={`井字棋第 ${r + 1} 行第 ${c + 1} 列${cell === 1 ? ' 玩家X' : cell === 2 ? ' BotO' : ''}`}
                    onClick={() => handleTttClick(idx)}
                  >
                    {cell === 1 ? '✕' : cell === 2 ? '◯' : ''}
                  </button>
                )
              })}
            </div>
          )}

          {/* 3. Connect Four */}
          {gameId === 'connect4' && (
            <div className="c4-wrap" onMouseLeave={() => setC4HoverCol(null)}>
              <div className="c4-col-indicators" aria-hidden="true">
                {Array.from({ length: C4_COLS }, (_, col) => (
                  <span
                    key={col}
                    className={`c4-col-dot${c4HoverCol === col && !botThinking && c4Outcome === 'playing' && findConnectFourDropRow(c4Board, col) >= 0 ? ' is-active' : ''}`}
                  />
                ))}
              </div>
              <div className="c4-board" role="grid" aria-label="四子棋棋盘">
                {c4Board.map((cell, idx) => {
                  const r = Math.floor(idx / C4_COLS)
                  const c = idx % C4_COLS
                  const colPlayable = findConnectFourDropRow(c4Board, c) >= 0
                  const disabled = botThinking || c4Outcome !== 'playing' || !colPlayable
                  return (
                    <button
                      key={idx}
                      type="button"
                      className="c4-slot-btn"
                      disabled={disabled}
                      aria-label={`四子棋第 ${c + 1} 列第 ${r + 1} 行${cell === 1 ? ' 玩家橙子' : cell === 2 ? ' Bot金子' : ''}`}
                      onMouseEnter={() => setC4HoverCol(c)}
                      onFocus={() => setC4HoverCol(c)}
                      onClick={() => handleC4Drop(c)}
                    >
                      {cell !== 0 && (
                        <span
                          className={`c4-disc ${cell === 1 ? 'is-player' : 'is-bot'}${idx === lastC4Idx ? ' is-last' : ''}${c4WinSet.has(idx) ? ' is-win' : ''}`}
                          aria-hidden="true"
                        />
                      )}
                    </button>
                  )
                })}
              </div>
            </div>
          )}

          {/* 4. Rock-Paper-Scissors (BO3) */}
          {gameId === 'rps' && (
            <div className="rps-arena" aria-label="猜拳对决台">
              <div className="rps-match-score">
                <div className="rps-side">
                  <span className="rps-side-label">你</span>
                  <div className="rps-hand-stage" aria-live="polite">
                    {rpsEmoji(rpsLastPlayer)}
                  </div>
                  <div className="rps-pips" aria-label={`你当前赢 ${rpsPlayerPts} 局`}>
                    {[0, 1].map((pip) => (
                      <span key={pip} className={`rps-pip${rpsPlayerPts > pip ? ' is-lit-player' : ''}`} />
                    ))}
                  </div>
                </div>

                <span className="rps-vs">VS</span>

                <div className="rps-side">
                  <span className="rps-side-label">{botName}</span>
                  <div className="rps-hand-stage" aria-live="polite">
                    {rpsEmoji(rpsLastBot)}
                  </div>
                  <div className="rps-pips" aria-label={`${botName} 当前赢 ${rpsBotPts} 局`}>
                    {[0, 1].map((pip) => (
                      <span key={pip} className={`rps-pip${rpsBotPts > pip ? ' is-lit-bot' : ''}`} />
                    ))}
                  </div>
                </div>
              </div>

              <span className="bot-arcade-hint">{rpsRoundNote}</span>

              <div className="rps-controls">
                {RPS_CHOICES.map((item) => (
                  <button
                    key={item.id}
                    type="button"
                    className="rps-choice-btn"
                    disabled={rpsOutcome !== 'playing'}
                    onClick={() => handleRpsPick(item.id)}
                  >
                    <span aria-hidden="true">{item.emoji}</span>
                    <span>{item.label}</span>
                  </button>
                ))}
              </div>
            </div>
          )}
        </div>

        <footer className="bot-arcade-foot">
          <div className="bot-arcade-scores">
            <span>
              胜 <strong>{currentScore.wins}</strong>
            </span>
            <span>
              负 <strong>{currentScore.losses}</strong>
            </span>
            <span>
              平 <strong>{currentScore.draws}</strong>
            </span>
          </div>

          <div className="bot-arcade-foot-actions">
            {(gameId === 'gomoku' || gameId === 'connect4') && (
              <button
                type="button"
                className="bot-arcade-action-btn"
                disabled={!canUndo}
                onClick={gameId === 'gomoku' ? handleGomokuUndo : handleC4Undo}
              >
                <IconArrowBackUp size={12} aria-hidden="true" />
                <span>悔棋</span>
              </button>
            )}
            <button
              type="button"
              className="bot-arcade-action-btn is-accent"
              onClick={() => resetCurrentGame(gameId)}
            >
              <IconRefresh size={12} aria-hidden="true" />
              <span>重来</span>
            </button>
          </div>
        </footer>
      </dialog>
    </div>
  )
}
