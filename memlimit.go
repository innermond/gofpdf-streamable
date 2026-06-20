/*
 * Copyright (c) 2013 Kurt Jung (Gmail: kurt.w.jung)
 *
 * Permission to use, copy, modify, and distribute this software for any
 * purpose with or without fee is hereby granted, provided that the above
 * copyright notice and this permission notice appear in all copies.
 *
 * THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES
 * WITH REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF
 * MERCHANTABILITY AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR
 * ANY SPECIAL, DIRECT, INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES
 * WHATSOEVER RESULTING FROM LOSS OF USE, DATA OR PROFITS, WHETHER IN AN
 * ACTION OF CONTRACT, NEGLIGENCE OR OTHER TORTIOUS ACTION, ARISING OUT OF
 * OR IN CONNECTION WITH THE USE OR PERFORMANCE OF THIS SOFTWARE.
 */

package gofpdf

const (
	// budgetFraction is the portion of detected available memory that a
	// single document may hold in RAM before spilling content to disk.
	budgetFraction = 0.20

	// budgetFloor is the minimum in-memory budget granted to a document
	// regardless of how little memory is detected.
	budgetFloor = 4 << 20 // 4 MB

	// budgetFallback is the budget used when no detection method is
	// available on the current platform.
	budgetFallback = 32 << 20 // 32 MB
)

// detectMemoryBudget returns the number of bytes of page and image content
// that a single document may keep in memory before spilling to disk. The
// budget is derived from, in order of preference: the Go runtime soft memory
// limit (GOMEMLIMIT, available when built with Go 1.19 or later), the memory
// available to the process as reported by the operating system, or a fixed
// conservative default.
func detectMemoryBudget() int64 {
	avail := goMemLimit()
	if avail <= 0 {
		avail = systemAvailableMemory()
	}
	var budget int64
	if avail > 0 {
		budget = int64(float64(avail) * budgetFraction)
	} else {
		budget = budgetFallback
	}
	if budget < budgetFloor {
		budget = budgetFloor
	}
	return budget
}
