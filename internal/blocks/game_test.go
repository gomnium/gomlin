package blocks_test

import (
	"fmt"
	"github.com/gomnium/gomlin/internal/blocks"
	"testing"
)

func TestMovementStopsAtLeftWall(t *testing.T) {
	g := blocks.New(func() int { return 0 })
	for range 20 {
		g.Input("left")
	}
	if g.State().X != 0 {
		t.Fatalf("left wall: %d", g.State().X)
	}
}

func TestClockwiseRotation(t *testing.T) {
	g := blocks.New(func() int { return 0 })
	g.Input("x")
	if g.State().Rotation != 1 {
		t.Fatal("clockwise rotation failed")
	}
}

func TestFallingPieceLandsOnFloor(t *testing.T) {
	g := blocks.New(func() int { return 0 })
	for range 20 {
		g.Tick()
	}
	want := [blocks.Width]int{0, 0, 0, 1, 1, 1, 1, 0, 0, 0}
	if got := g.State().Board[19]; got != want {
		t.Fatalf("floor row: got %v, want %v", got, want)
	}
}

func TestRowsClearScoreAndSpeedProgress(t *testing.T) {
	g := blocks.New(func() int { return 1 })
	initial := g.Interval()
	for range 5 {
		for column := 0; column < 5; column++ {
			for range 20 {
				g.Input("left")
			}
			for range column * 2 {
				g.Input("right")
			}
			g.Input("space")
		}
	}
	s := g.State()
	if s.Lines != 10 || s.Level != 2 || s.Score != 2400 {
		t.Fatalf("cleared rows: %+v", s)
	}
	if s.Board != [blocks.Height][blocks.Width]int{} || g.Interval() >= initial {
		t.Fatal("rows or fall speed did not progress")
	}
}

func TestPauseSuppressesGameplayInput(t *testing.T) {
	g := blocks.New(func() int { return 1 })
	g.Pause()
	before := g.State()
	g.Tick()
	g.Input("left")
	g.Input("space")
	if g.State() != before {
		t.Fatal("paused game moved")
	}
}

func TestResumeRestoresFalling(t *testing.T) {
	g := blocks.New(func() int { return 1 })
	g.Pause()
	g.Input("p")
	g.Tick()
	if g.State().Y != 1 {
		t.Fatal("resume did not fall")
	}
}

func TestStackReachingSpawnEndsGame(t *testing.T) {
	g := blocks.New(func() int { return 1 })
	for range 10 {
		g.Input("space")
	}
	if !g.State().Over {
		t.Fatal("stack reaching spawn must end game")
	}
}

func TestGameOverSuppressesGameplayInput(t *testing.T) {
	g := blocks.New(func() int { return 1 })
	for range 10 {
		g.Input("space")
	}
	before := g.State()
	g.Tick()
	g.Input("left")
	g.Input("space")
	if g.State() != before {
		t.Fatal("game over moved")
	}
}

func TestRestartAfterGameOverStartsFreshGame(t *testing.T) {
	g := blocks.New(func() int { return 1 })
	for range 10 {
		g.Input("space")
	}
	g.Input("r")
	want := blocks.New(func() int { return 1 }).State()
	if g.State() != want {
		t.Fatal("restart did not reset game")
	}
}

func TestSevenShapesReturnAfterFourRotations(t *testing.T) {
	for piece := 0; piece < 7; piece++ {
		t.Run(fmt.Sprint(piece), func(t *testing.T) {
			g := blocks.New(func() int { return piece })
			initial := g.State()
			for range 4 {
				g.Input("x")
			}
			if g.State() != initial {
				t.Fatal("four rotations changed state")
			}
		})
	}
}

func TestSevenShapesSupportInverseRotation(t *testing.T) {
	for piece := 0; piece < 7; piece++ {
		t.Run(fmt.Sprint(piece), func(t *testing.T) {
			g := blocks.New(func() int { return piece })
			initial := g.State()
			g.Input("z")
			g.Input("x")
			if g.State() != initial {
				t.Fatal("inverse rotation failed")
			}
		})
	}
}

func TestSevenShapesLandAboveExistingStack(t *testing.T) {
	for piece := 0; piece < 7; piece++ {
		t.Run(fmt.Sprint(piece), func(t *testing.T) {
			g := blocks.New(func() int { return piece })
			g.Input("space")
			for range 20 {
				g.Tick()
			}
			occupied := 0
			for _, row := range g.State().Board {
				for _, cell := range row {
					if cell != 0 {
						occupied++
					}
				}
			}
			if occupied != 8 {
				t.Fatalf("stack has %d occupied cells, want two non-overlapping pieces (8)", occupied)
			}
		})
	}
}

func TestRotationCannotCrossRightWall(t *testing.T) {
	g := blocks.New(func() int { return 0 })
	g.Input("x")
	for range 20 {
		g.Input("right")
	}
	before := g.State()
	g.Input("x")
	if g.State() != before {
		t.Fatal("rotation crossed right wall")
	}
}

func TestRotationUsesPiecePivot(t *testing.T) {
	// T rotates about (1, 1), which remains occupied in every orientation.
	want := [4]blocks.Cell{{2, 1}, {1, 0}, {1, 1}, {1, 2}}
	if got := blocks.Cells(2, 1); got != want {
		t.Fatalf("T after a clockwise turn = %v, want %v", got, want)
	}
	for rotation := range 4 {
		if blocks.Cells(1, rotation) != blocks.Cells(1, 0) {
			t.Fatal("square changed footprint")
		}
	}
}
