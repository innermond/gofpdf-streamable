//go:build go1.19
// +build go1.19

package gofpdf

import (
	"math"
	"runtime/debug"
	"testing"
)

// TestDetectMemoryBudgetWithGoMemLimit verifies that the budget honors the
// runtime soft memory limit (GOMEMLIMIT) when one is set.
func TestDetectMemoryBudgetWithGoMemLimit(t *testing.T) {
	prev := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(prev)

	limit := int64(1 << 30) // 1 GB
	debug.SetMemoryLimit(limit)
	budget := detectMemoryBudget()
	want := int64(float64(limit) * budgetFraction)
	if budget != want {
		t.Errorf("budget with GOMEMLIMIT=1GB: got %d, want %d", budget, want)
	}
}

// TestDetectMemoryBudgetFloor verifies that the budget never drops below the
// floor even when the detected memory is tiny.
func TestDetectMemoryBudgetFloor(t *testing.T) {
	prev := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(prev)

	debug.SetMemoryLimit(1 << 20) // 1 MB; 20% of this is far below the floor
	budget := detectMemoryBudget()
	if budget != budgetFloor {
		t.Errorf("budget with GOMEMLIMIT=1MB: got %d, want floor %d", budget, budgetFloor)
	}
}

// TestDetectMemoryBudgetNoLimit verifies that detection falls back to the
// operating system or the fixed default when no GOMEMLIMIT is set, and that
// the result respects the floor.
func TestDetectMemoryBudgetNoLimit(t *testing.T) {
	prev := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(prev)

	debug.SetMemoryLimit(math.MaxInt64) // "no limit"
	budget := detectMemoryBudget()
	if budget < budgetFloor {
		t.Errorf("budget without GOMEMLIMIT: got %d, want at least %d", budget, budgetFloor)
	}
}

// TestGoMemLimitUnset verifies that goMemLimit reports 0 when no runtime
// limit is in effect.
func TestGoMemLimitUnset(t *testing.T) {
	prev := debug.SetMemoryLimit(-1)
	defer debug.SetMemoryLimit(prev)

	debug.SetMemoryLimit(math.MaxInt64)
	if lim := goMemLimit(); lim != 0 {
		t.Errorf("goMemLimit with no limit set: got %d, want 0", lim)
	}
}
