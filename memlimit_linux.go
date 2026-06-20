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
	"bufio"
	"bytes"
	"io/ioutil"
	"os"
	"strconv"
	"strings"
)

// systemAvailableMemory returns the number of bytes of memory available to
// the process, or 0 if it cannot be determined. On Linux this is the smaller
// of the host memory reported available by /proc/meminfo and the cgroup
// memory limit, if one is in effect; the cgroup limit is what matters inside
// containers, where /proc/meminfo reflects the host rather than the
// container.
func systemAvailableMemory() int64 {
	avail := procMeminfoAvailable("/proc/meminfo")
	cg := cgroupMemoryLimit("/sys/fs/cgroup")
	if cg > 0 && (avail == 0 || cg < avail) {
		avail = cg
	}
	return avail
}

// procMeminfoAvailable parses the available memory, in bytes, from a file in
// /proc/meminfo format. It prefers the MemAvailable field (Linux 3.14+) and
// falls back to the classic estimate MemFree + Buffers + Cached on older
// kernels. It returns 0 on any error.
func procMeminfoAvailable(path string) int64 {
	file, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer file.Close()
	var memFree, buffers, cached int64
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		// Lines are of the form "MemAvailable:   12345678 kB"
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemAvailable:":
			return kb << 10
		case "MemFree:":
			memFree = kb << 10
		case "Buffers:":
			buffers = kb << 10
		case "Cached:":
			cached = kb << 10
		}
	}
	return memFree + buffers + cached
}

// cgroupMemoryLimit returns the cgroup memory limit, in bytes, that applies
// to the process, or 0 if no limit is set or it cannot be determined. Both
// cgroup v2 (memory.max) and v1 (memory/memory.limit_in_bytes) layouts are
// checked.
func cgroupMemoryLimit(root string) int64 {
	// cgroup v2: the file contains a byte count or the literal "max"
	if limit := readCgroupValue(root + "/memory.max"); limit > 0 {
		return limit
	}
	// cgroup v1: an unset limit appears as a huge number (PAGE_COUNTER_MAX),
	// which is filtered out by the sanity check in readCgroupValue
	return readCgroupValue(root + "/memory/memory.limit_in_bytes")
}

// readCgroupValue reads a single integer from a cgroup file, returning 0 if
// the file is missing, holds "max", or holds a value too large to be a real
// limit (cgroup v1 reports roughly 2^63 when no limit is configured).
func readCgroupValue(path string) int64 {
	content, err := ioutil.ReadFile(path)
	if err != nil {
		return 0
	}
	s := string(bytes.TrimSpace(content))
	if s == "max" {
		return 0
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 || v >= 1<<62 {
		return 0
	}
	return v
}
