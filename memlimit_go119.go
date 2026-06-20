//go:build go1.19
// +build go1.19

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

import (
	"math"
	"runtime/debug"
)

// goMemLimit returns the Go runtime soft memory limit (GOMEMLIMIT), or 0 if
// no limit has been set. This is the most reliable signal in containerized
// deployments, where operators declare the memory actually granted to the
// process. Requires Go 1.19 or later; older toolchains compile the stub in
// memlimit_prego119.go instead.
func goMemLimit() int64 {
	// debug.SetMemoryLimit(-1) reads the current limit without changing it;
	// it returns math.MaxInt64 when no limit has been set.
	lim := debug.SetMemoryLimit(-1)
	if lim > 0 && lim < math.MaxInt64 {
		return lim
	}
	return 0
}
