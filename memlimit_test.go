package gofpdf

import (
	"testing"
)

// TestDetectMemoryBudget verifies that the detected budget always respects
// the floor, whatever detection method is in effect on the platform running
// the tests.
func TestDetectMemoryBudget(t *testing.T) {
	budget := detectMemoryBudget()
	if budget < budgetFloor {
		t.Errorf("budget: got %d, want at least %d", budget, budgetFloor)
	}
	t.Logf("detected memory budget: %d bytes (%.1f MB)", budget, float64(budget)/(1<<20))
}

// TestSystemAvailableMemory verifies that the live system reports a sane
// value on the platform running the tests.
func TestSystemAvailableMemory(t *testing.T) {
	avail := systemAvailableMemory()
	if avail < 0 {
		t.Errorf("systemAvailableMemory returned negative value %d", avail)
	}
	t.Logf("system available memory: %d bytes (%.1f MB)", avail, float64(avail)/(1<<20))
}
