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
	"crypto/rand"
	"fmt"
	"io"
	"io/ioutil"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
)

// spoolRootDir is the folder, relative to the process working directory,
// under which every document places its temporary spool folder.
const spoolRootDir = ".gofpdf-spool"

// spoolDocCounter numbers the documents created by this process so that
// concurrently open documents get distinct spool folders.
var spoolDocCounter uint64

// newSpoolDocID returns a unique name for a document spool folder. It embeds
// the process ID (used by the stale-folder sweep to detect folders abandoned
// by crashed processes), a per-process counter and a few random bytes.
func newSpoolDocID() string {
	count := atomic.AddUint64(&spoolDocCounter, 1)
	var rnd [4]byte
	_, _ = rand.Read(rnd[:])
	return fmt.Sprintf("p%d-%d-%x", os.Getpid(), count, rnd)
}

// spoolManager owns the temporary spool folder and the in-memory budget of a
// single document. Buffers attached to the manager keep their content in RAM
// until the cumulative budget is exhausted, after which they spill to files
// inside the spool folder.
type spoolManager struct {
	root   string      // spool root, normally spoolRootDir
	docID  string      // name of this document's folder under root
	dir    string      // full folder path; "" until lazily created
	budget int64       // bytes of content allowed in RAM
	used   int64       // bytes of content currently held in RAM
	seq    int         // counter making spool file names unique across sharing instances
	closed bool        // set by cleanup; no further files may be created
	onErr  func(error) // sticky error sink, normally Fpdf.SetError
}

// newSpoolManager returns a manager that allows budget bytes of buffered
// content to live in RAM and reports disk failures to onErr.
func newSpoolManager(budget int64, onErr func(error)) *spoolManager {
	return &spoolManager{
		root:   spoolRootDir,
		docID:  newSpoolDocID(),
		budget: budget,
		onErr:  onErr,
	}
}

// fail reports a disk error through the manager's error sink.
func (m *spoolManager) fail(err error) {
	if m.onErr != nil {
		m.onErr(err)
	}
}

// uniqueName prefixes name with a manager-wide sequence number. Buffers from
// different Fpdf instances may share one manager (a document and the
// templates attached to it), so logical names alone are not unique.
func (m *spoolManager) uniqueName(name string) string {
	m.seq++
	return fmt.Sprintf("%04d-%s", m.seq, name)
}

// reserve attempts to claim n more bytes of in-memory budget. It returns
// false if doing so would exceed the budget, in which case the caller is
// expected to spill to disk instead.
func (m *spoolManager) reserve(n int64) bool {
	if m.used+n > m.budget {
		return false
	}
	m.used += n
	return true
}

// release returns n bytes of in-memory budget claimed earlier with reserve.
func (m *spoolManager) release(n int64) {
	m.used -= n
	if m.used < 0 {
		m.used = 0
	}
}

// newFile creates a file with the given name inside the document's spool
// folder, creating the folder on first use.
func (m *spoolManager) newFile(name string) (*os.File, error) {
	if m.closed {
		return nil, fmt.Errorf("spool folder has already been removed")
	}
	if m.dir == "" {
		dir := filepath.Join(m.root, m.docID)
		err := os.MkdirAll(dir, 0755)
		if err != nil {
			return nil, err
		}
		m.dir = dir
	}
	return os.Create(filepath.Join(m.dir, name))
}

// cleanup removes the document's spool folder and everything in it. It is
// idempotent and safe to call on managers that never created a folder. The
// spool root itself is removed when it has no folders left.
func (m *spoolManager) cleanup() {
	m.closed = true
	if m.dir == "" {
		return
	}
	os.RemoveAll(m.dir)
	m.dir = ""
	// Remove the root as well if this was the last document; ignore the
	// error that occurs when other documents still have folders in it.
	os.Remove(m.root)
}

// sweepStaleSpoolFolders removes spool folders left behind by processes that
// no longer exist, for example after a crash. It is best-effort: all errors
// are ignored, and folders whose owning process cannot be determined are left
// alone.
func sweepStaleSpoolFolders(root string) {
	entries, err := ioutil.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, ok := spoolFolderPid(entry.Name())
		if ok && !pidAlive(pid) {
			os.RemoveAll(filepath.Join(root, entry.Name()))
		}
	}
	os.Remove(root)
}

// spoolFolderPid extracts the process ID embedded in a spool folder name of
// the form "p<pid>-<counter>-<random>".
func spoolFolderPid(name string) (pid int, ok bool) {
	if !strings.HasPrefix(name, "p") {
		return 0, false
	}
	end := strings.Index(name, "-")
	if end < 2 {
		return 0, false
	}
	pid, err := strconv.Atoi(name[1:end])
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

// spillBuffer is a replacement for bytes.Buffer that holds its content in
// RAM while the document's memory budget allows it and transparently moves to
// a file in the spool folder once the budget is exhausted. The zero value is
// not usable; create instances with newSpillBuffer.
//
// A spilled buffer can be suspended: its file handle and write cache are
// released while the content stays on disk. This keeps the number of open
// file descriptors and write caches bounded for documents with thousands of
// pages. Suspended buffers reopen automatically on the next operation.
type spillBuffer struct {
	mgr      *spoolManager
	name     string        // spool file name used if this buffer spills
	mem      *bytes.Buffer // in-memory content; nil once spilled
	reserved int64         // bytes of budget held by mem
	onDisk   bool          // content lives in the spool file
	file     *os.File      // open handle; nil until spilled or while suspended
	w        *bufio.Writer // buffered writer over file; nil while suspended
	size     int64         // total content length
	failed   bool          // a disk error occurred; writes are discarded
}

// newSpillBuffer returns an empty buffer attached to the given manager. The
// name, made unique within the manager, is used as the spool file name if the
// buffer ever spills to disk.
func newSpillBuffer(mgr *spoolManager, name string) *spillBuffer {
	return &spillBuffer{
		mgr:  mgr,
		name: mgr.uniqueName(name),
		mem:  new(bytes.Buffer),
	}
}

// spilled reports whether the buffer content lives on disk.
func (b *spillBuffer) spilled() bool {
	return b.onDisk
}

// fail records a disk error and turns the buffer into a discard sink so that
// PDF generation stops cleanly through the document's sticky error.
func (b *spillBuffer) fail(err error) {
	b.failed = true
	b.mgr.fail(err)
}

// spill moves the buffer content from RAM to a newly created spool file.
func (b *spillBuffer) spill() {
	file, err := b.mgr.newFile(b.name)
	if err != nil {
		b.fail(err)
		return
	}
	b.onDisk = true
	b.file = file
	b.w = bufio.NewWriter(file)
	if b.mem.Len() > 0 {
		_, err = b.w.Write(b.mem.Bytes())
		if err != nil {
			b.fail(err)
		}
	}
	b.mgr.release(b.reserved)
	b.reserved = 0
	b.mem = nil
}

// suspend flushes a spilled buffer and closes its file handle and write
// cache; the content remains in the spool file. Operations on a suspended
// buffer reopen the file automatically. Suspending an in-memory buffer is a
// no-op.
func (b *spillBuffer) suspend() {
	if !b.onDisk || b.file == nil || b.failed {
		return
	}
	b.flush()
	b.file.Close()
	b.file = nil
	b.w = nil
}

// reopen restores the file handle of a suspended buffer, positioned for
// appending.
func (b *spillBuffer) reopen() {
	if b.file != nil || !b.onDisk || b.failed {
		return
	}
	if b.mgr.dir == "" {
		b.fail(fmt.Errorf("spool folder no longer exists"))
		return
	}
	file, err := os.OpenFile(filepath.Join(b.mgr.dir, b.name), os.O_RDWR|os.O_APPEND, 0644)
	if err != nil {
		b.fail(err)
		return
	}
	b.file = file
	b.w = bufio.NewWriter(file)
}

// Write appends p to the buffer, spilling to disk if the in-memory budget
// does not accommodate it.
func (b *spillBuffer) Write(p []byte) (int, error) {
	if b.failed {
		return len(p), nil
	}
	if !b.spilled() {
		n := int64(len(p))
		if b.mgr.reserve(n) {
			b.reserved += n
			b.mem.Write(p)
			b.size += n
			return len(p), nil
		}
		b.spill()
	} else {
		b.reopen()
	}
	if b.failed {
		return len(p), nil
	}
	_, err := b.w.Write(p)
	if err != nil {
		b.fail(err)
		return len(p), nil
	}
	b.size += int64(len(p))
	return len(p), nil
}

// WriteString appends s to the buffer.
func (b *spillBuffer) WriteString(s string) (int, error) {
	return b.Write([]byte(s))
}

// printf appends a formatted string to the buffer.
func (b *spillBuffer) printf(fmtStr string, args ...interface{}) {
	b.WriteString(fmt.Sprintf(fmtStr, args...))
}

// ReadFrom appends the full content of r to the buffer.
func (b *spillBuffer) ReadFrom(r io.Reader) (int64, error) {
	data, err := ioutil.ReadAll(r)
	if err != nil {
		b.fail(err)
		return 0, nil
	}
	b.Write(data)
	return int64(len(data)), nil
}

// Len returns the number of bytes of content in the buffer.
func (b *spillBuffer) Len() int {
	return int(b.size)
}

// flush pushes any data sitting in the write-side cache to the backing file
// so that it can be read back.
func (b *spillBuffer) flush() {
	if b.w != nil {
		err := b.w.Flush()
		if err != nil {
			b.fail(err)
		}
	}
}

// Bytes returns the buffer content. For a spilled buffer the content is read
// back from disk into a transient slice; callers should hold on to it only as
// long as needed.
func (b *spillBuffer) Bytes() []byte {
	if b.failed {
		return nil
	}
	if !b.spilled() {
		return b.mem.Bytes()
	}
	b.reopen()
	b.flush()
	if b.failed {
		return nil
	}
	data := make([]byte, b.size)
	_, err := b.file.ReadAt(data, 0)
	if err != nil && err != io.EOF {
		b.fail(err)
		return nil
	}
	return data
}

// String returns the buffer content as a string.
func (b *spillBuffer) String() string {
	return string(b.Bytes())
}

// Truncate discards all but the first n bytes of the buffer content. Only
// n == 0, a full reset, is supported; this is the only form the library uses.
func (b *spillBuffer) Truncate(n int) {
	if n != 0 {
		b.fail(fmt.Errorf("spillBuffer.Truncate supports only n == 0, got %d", n))
		return
	}
	if b.failed {
		return
	}
	b.size = 0
	if !b.spilled() {
		b.mgr.release(b.reserved)
		b.reserved = 0
		b.mem.Reset()
		return
	}
	b.reopen()
	if b.failed {
		return
	}
	b.w.Reset(b.file)
	err := b.file.Truncate(0)
	if err == nil {
		_, err = b.file.Seek(0, io.SeekStart)
	}
	if err != nil {
		b.fail(err)
	}
}

// WriteTo writes the buffer content to w and resets the buffer to empty,
// matching the draining behavior of bytes.Buffer.WriteTo.
func (b *spillBuffer) WriteTo(w io.Writer) (int64, error) {
	if b.failed {
		return 0, nil
	}
	if !b.spilled() {
		n, err := b.mem.WriteTo(w)
		b.mgr.release(b.reserved)
		b.reserved = 0
		b.size = 0
		return n, err
	}
	b.reopen()
	b.flush()
	if b.failed {
		return 0, nil
	}
	_, err := b.file.Seek(0, io.SeekStart)
	if err != nil {
		b.fail(err)
		return 0, nil
	}
	n, err := io.Copy(w, b.file)
	if err != nil {
		return n, err
	}
	b.Truncate(0)
	return n, nil
}

// release frees everything held by the buffer: its in-memory budget and, if
// it spilled, its backing file. The buffer must not be used afterwards.
func (b *spillBuffer) release() {
	if b.mem != nil {
		b.mgr.release(b.reserved)
		b.reserved = 0
		b.mem = nil
	}
	if b.file != nil {
		b.file.Close()
		b.file = nil
		b.w = nil
	}
	if b.onDisk && b.mgr.dir != "" {
		os.Remove(filepath.Join(b.mgr.dir, b.name))
	}
	b.onDisk = false
	b.size = 0
}
