// Package blocks implements Gomlin Blocks, an original, entirely local game.
// It has no I/O, clock, or workflow dependencies. Callers supply pieces and ticks.
package blocks

import "time"

const Width, Height = 10, 20

type Cell struct{ X, Y int }

// State is a value snapshot; changing it cannot change the game.
type State struct {
	Board                       [Height][Width]int
	Piece, Next, X, Y, Rotation int
	Score, Lines, Level         int
	Paused, Over                bool
}

type Game struct {
	state State
	next  func() int
}

// Each shape is original coordinate data in its spawn orientation.
var shapes = [7][4]Cell{
	{{0, 1}, {1, 1}, {2, 1}, {3, 1}},
	{{1, 0}, {2, 0}, {1, 1}, {2, 1}},
	{{1, 0}, {0, 1}, {1, 1}, {2, 1}},
	{{1, 0}, {2, 0}, {0, 1}, {1, 1}},
	{{0, 0}, {1, 0}, {1, 1}, {2, 1}},
	{{0, 0}, {0, 1}, {1, 1}, {2, 1}},
	{{2, 0}, {0, 1}, {1, 1}, {2, 1}},
}

func Cells(piece, rotation int) [4]Cell {
	cells := shapes[piece]
	if piece == 1 {
		return cells
	}
	// The long piece rotates within a 4×4 well. All other turning pieces
	// use the center of their 3×3 well as a stationary pivot.
	edge := 2
	if piece == 0 {
		edge = 3
	}
	for range rotation % 4 {
		for i, c := range cells {
			cells[i] = Cell{edge - c.Y, c.X}
		}
	}
	return cells
}

// New takes a piece source returning 0..6. The caller owns randomness.
func New(next func() int) *Game {
	g := &Game{next: next}
	g.state.Level = 1
	g.state.Next = g.draw()
	g.spawn()
	return g
}
func (g *Game) draw() int {
	n := g.next() % 7
	if n < 0 {
		n += 7
	}
	return n
}
func (g *Game) State() State { return g.state }
func (g *Game) Pause()       { g.state.Paused = true }
func (g *Game) Interval() time.Duration {
	return max(80*time.Millisecond, 800*time.Millisecond-time.Duration(g.state.Level-1)*60*time.Millisecond)
}
func (g *Game) fits(x, y, r int) bool {
	for _, c := range Cells(g.state.Piece, r) {
		px, py := x+c.X, y+c.Y
		if px < 0 || px >= Width || py < 0 || py >= Height || g.state.Board[py][px] != 0 {
			return false
		}
	}
	return true
}
func (g *Game) spawn() {
	s := &g.state
	s.Piece, s.Next, s.X, s.Y, s.Rotation = s.Next, g.draw(), 3, 0, 0
	s.Over = !g.fits(s.X, s.Y, 0)
}
func (g *Game) move(x, y, r int) bool {
	if !g.fits(x, y, r) {
		return false
	}
	g.state.X, g.state.Y, g.state.Rotation = x, y, r
	return true
}
func (g *Game) drop() bool {
	s := &g.state
	if g.move(s.X, s.Y+1, s.Rotation) {
		return true
	}
	for _, c := range Cells(s.Piece, s.Rotation) {
		s.Board[s.Y+c.Y][s.X+c.X] = s.Piece + 1
	}
	cleared := 0
	for y := Height - 1; y >= 0; y-- {
		full := true
		for _, v := range s.Board[y] {
			if v == 0 {
				full = false
				break
			}
		}
		if !full {
			continue
		}
		for row := y; row > 0; row-- {
			s.Board[row] = s.Board[row-1]
		}
		s.Board[0] = [Width]int{}
		cleared++
		y++
	}
	s.Score += [5]int{0, 100, 300, 500, 800}[cleared] * s.Level
	s.Lines += cleared
	s.Level = 1 + s.Lines/10
	g.spawn()
	return false
}
func (g *Game) Tick() {
	if !g.state.Paused && !g.state.Over {
		g.drop()
	}
}
func (g *Game) Input(key string) {
	s := &g.state
	if key == "r" {
		*g = *New(g.next)
		return
	}
	if key == "p" {
		s.Paused = !s.Paused
		return
	}
	if s.Paused || s.Over {
		return
	}
	switch key {
	case "left":
		g.move(s.X-1, s.Y, s.Rotation)
	case "right":
		g.move(s.X+1, s.Y, s.Rotation)
	case "up", "x", "X":
		g.move(s.X, s.Y, (s.Rotation+1)%4)
	case "z", "Z":
		g.move(s.X, s.Y, (s.Rotation+3)%4)
	case "down":
		if g.drop() {
			s.Score++
		}
	case "space", " ":
		for g.drop() {
			s.Score += 2
		}
	}
}
