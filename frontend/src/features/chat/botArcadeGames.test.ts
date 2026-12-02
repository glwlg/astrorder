import { describe, expect, it } from 'vitest'
import {
  C4_COLS,
  C4_ROWS,
  GOMOKU_SIZE,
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
} from './botArcadeGames'

describe('botArcadeGames', () => {
  it('detects 5-in-a-row wins in Gomoku and makes AI take immediate wins & blocks', () => {
    const board = createGomokuBoard()
    // Player forms 4 in a row horizontally at row 6, cols 4..7
    for (const c of [4, 5, 6, 7]) board[6 * GOMOKU_SIZE + c] = 1
    expect(checkGomokuResult(board).outcome).toBe('playing')

    // Bot MUST block at col 3 or col 8
    const block = pickGomokuMove(board, 'serious', () => 0.1)
    expect([6 * GOMOKU_SIZE + 3, 6 * GOMOKU_SIZE + 8]).toContain(block.index)
    expect(block.playerThreat).toBe(true)

    // If bot also has 4 in a row at row 4, cols 2..5, bot takes immediate winning 5th stone
    for (const c of [2, 3, 4, 5]) board[4 * GOMOKU_SIZE + c] = 2
    const winMove = pickGomokuMove(board, 'serious', () => 0.1)
    expect([4 * GOMOKU_SIZE + 1, 4 * GOMOKU_SIZE + 6]).toContain(winMove.index)

    board[winMove.index] = 2
    const res = checkGomokuResult(board)
    expect(res.outcome).toBe('bot')
    expect(res.winCells).toHaveLength(5)
  })

  it('plays unbeatable Tic-Tac-Toe in serious mode and detects winning lines', () => {
    const board = createTicTacToeBoard()
    board[0] = 1
    board[1] = 1
    const move = pickTicTacToeMove(board, 'serious', () => 0)
    expect(move.index).toBe(2) // Must block top row
    expect(move.playerThreat).toBe(true)

    // Verify win detection on diagonal
    const winBoard = createTicTacToeBoard()
    winBoard[0] = 1
    winBoard[4] = 1
    winBoard[8] = 1
    expect(checkTicTacToeResult(winBoard)).toEqual({
      outcome: 'player',
      winCells: [0, 4, 8],
    })
  })

  it('handles Connect Four gravity drops, diagonal wins, and AI immediate block/win', () => {
    const board = createConnectFourBoard()
    expect(findConnectFourDropRow(board, 3)).toBe(C4_ROWS - 1)

    // Player stacks 3 vertically in column 2 -> bot must drop on column 2 to block
    board[5 * C4_COLS + 2] = 1
    board[4 * C4_COLS + 2] = 1
    board[3 * C4_COLS + 2] = 1
    const block = pickConnectFourMove(board, 'serious', () => 0.1)
    expect(block.col).toBe(2)
    expect(block.row).toBe(2)
    expect(block.playerThreat).toBe(true)

    // Diagonal 4-in-a-row win detection
    const diag = createConnectFourBoard()
    diag[5 * C4_COLS + 1] = 2
    diag[4 * C4_COLS + 2] = 2
    diag[3 * C4_COLS + 3] = 2
    diag[2 * C4_COLS + 4] = 2
    const res = checkConnectFourResult(diag)
    expect(res.outcome).toBe('bot')
    expect(res.winCells).toHaveLength(4)
  })

  it('judges Rock-Paper-Scissors rounds accurately and adapts mildly in serious mode', () => {
    expect(judgeRpsRound('rock', 'scissors')).toBe('player')
    expect(judgeRpsRound('scissors', 'paper')).toBe('player')
    expect(judgeRpsRound('paper', 'rock')).toBe('player')
    expect(judgeRpsRound('rock', 'paper')).toBe('bot')
    expect(judgeRpsRound('rock', 'rock')).toBe('draw')

    // Serious mode counters repeated 'rock' when rng < 0.4
    expect(pickRpsBotChoice(['rock', 'rock'], 'serious', () => 0.2)).toBe('paper')
    expect(pickRpsBotChoice(['rock', 'rock'], 'chill', () => 0.0)).toBe('rock')
  })
})
