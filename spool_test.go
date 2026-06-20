package gofpdf

import (
	"bytes"
	"fmt"
	"io/ioutil"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testSpoolManager returns a manager rooted in a fresh temporary directory so
// tests never touch the real working directory, plus a sticky error slot that
// mimics Fpdf.err.
func testSpoolManager(t *testing.T, budget int64) (*spoolManager, *error) {
	t.Helper()
	root, err := ioutil.TempDir("", "gofpdf-spool-test")
	if err != nil {
		t.Fatal(err)
	}
	var sticky error
	mgr := newSpoolManager(budget, func(e error) {
		if sticky == nil && e != nil {
			sticky = e
		}
	})
	mgr.root = root
	cleanupDir := root
	t.Cleanup(func() { os.RemoveAll(cleanupDir) })
	return mgr, &sticky
}

func TestSpillBufferStaysInMemoryUnderBudget(t *testing.T) {
	mgr, sticky := testSpoolManager(t, 1<<20)
	buf := newSpillBuffer(mgr, "doc.bin")

	buf.WriteString("hello ")
	buf.WriteString("world")

	if buf.spilled() {
		t.Error("buffer spilled despite being under budget")
	}
	if got := buf.String(); got != "hello world" {
		t.Errorf("content: got %q, want %q", got, "hello world")
	}
	if buf.Len() != 11 {
		t.Errorf("Len: got %d, want 11", buf.Len())
	}
	if mgr.dir != "" {
		t.Error("spool folder was created even though nothing spilled")
	}
	if *sticky != nil {
		t.Errorf("unexpected error: %v", *sticky)
	}
}

func TestSpillBufferSpillsWhenBudgetExceeded(t *testing.T) {
	mgr, sticky := testSpoolManager(t, 16) // tiny budget
	buf := newSpillBuffer(mgr, "doc.bin")

	buf.WriteString("0123456789") // fits (10 <= 16)
	if buf.spilled() {
		t.Fatal("buffer spilled too early")
	}
	buf.WriteString("0123456789") // 20 > 16: must spill
	if !buf.spilled() {
		t.Fatal("buffer did not spill after exceeding budget")
	}
	if got := buf.String(); got != "01234567890123456789" {
		t.Errorf("content after spill: got %q", got)
	}
	if buf.Len() != 20 {
		t.Errorf("Len after spill: got %d, want 20", buf.Len())
	}
	// the spool file must exist inside the manager folder; its name carries
	// a uniqueness prefix followed by the logical buffer name
	files, err := ioutil.ReadDir(mgr.dir)
	if err != nil || len(files) != 1 || !strings.HasSuffix(files[0].Name(), "-doc.bin") {
		t.Errorf("spool folder contents wrong: %v, err %v", files, err)
	}
	if *sticky != nil {
		t.Errorf("unexpected error: %v", *sticky)
	}
}

func TestSpillBufferZeroBudgetGoesStraightToDisk(t *testing.T) {
	mgr, sticky := testSpoolManager(t, 0)
	buf := newSpillBuffer(mgr, "doc.bin")

	buf.WriteString("x")
	if !buf.spilled() {
		t.Error("buffer with zero budget did not spill on first write")
	}
	if got := buf.String(); got != "x" {
		t.Errorf("content: got %q, want %q", got, "x")
	}
	if *sticky != nil {
		t.Errorf("unexpected error: %v", *sticky)
	}
}

func TestSpillBufferPrintf(t *testing.T) {
	mgr, _ := testSpoolManager(t, 1<<20)
	buf := newSpillBuffer(mgr, "doc.bin")

	buf.printf("%d obj <</Length %d>>", 12, 345)
	if got := buf.String(); got != "12 obj <</Length 345>>" {
		t.Errorf("printf content: got %q", got)
	}
}

func TestSpillBufferReadFrom(t *testing.T) {
	for _, budget := range []int64{0, 1 << 20} {
		mgr, sticky := testSpoolManager(t, budget)
		buf := newSpillBuffer(mgr, "doc.bin")

		n, _ := buf.ReadFrom(strings.NewReader("stream-data"))
		if n != 11 {
			t.Errorf("budget %d: ReadFrom returned %d, want 11", budget, n)
		}
		if got := buf.String(); got != "stream-data" {
			t.Errorf("budget %d: content got %q", budget, got)
		}
		if *sticky != nil {
			t.Errorf("budget %d: unexpected error: %v", budget, *sticky)
		}
	}
}

func TestSpillBufferTruncateAndRewrite(t *testing.T) {
	// mirrors the replaceAliases pattern: String -> Truncate(0) -> WriteString
	for _, budget := range []int64{0, 1 << 20} {
		mgr, sticky := testSpoolManager(t, budget)
		buf := newSpillBuffer(mgr, "page-000001.bin")

		buf.WriteString("page with {nb} alias")
		s := buf.String()
		s = strings.Replace(s, "{nb}", "42", -1)
		buf.Truncate(0)
		if buf.Len() != 0 {
			t.Errorf("budget %d: Len after truncate: got %d, want 0", budget, buf.Len())
		}
		buf.WriteString(s)
		if got := buf.String(); got != "page with 42 alias" {
			t.Errorf("budget %d: content after rewrite: got %q", budget, got)
		}
		if buf.Len() != 18 {
			t.Errorf("budget %d: Len after rewrite: got %d, want 18", budget, buf.Len())
		}
		if *sticky != nil {
			t.Errorf("budget %d: unexpected error: %v", budget, *sticky)
		}
	}
}

func TestSpillBufferWriteTo(t *testing.T) {
	for _, budget := range []int64{0, 1 << 20} {
		mgr, sticky := testSpoolManager(t, budget)
		buf := newSpillBuffer(mgr, "doc.bin")

		content := strings.Repeat("0123456789", 100)
		buf.WriteString(content)

		var out bytes.Buffer
		n, err := buf.WriteTo(&out)
		if err != nil {
			t.Fatalf("budget %d: WriteTo error: %v", budget, err)
		}
		if n != int64(len(content)) {
			t.Errorf("budget %d: WriteTo returned %d, want %d", budget, n, len(content))
		}
		if out.String() != content {
			t.Errorf("budget %d: WriteTo produced wrong content", budget)
		}
		// bytes.Buffer.WriteTo drains the buffer; spillBuffer must do the same
		if buf.Len() != 0 {
			t.Errorf("budget %d: Len after WriteTo: got %d, want 0", budget, buf.Len())
		}
		if *sticky != nil {
			t.Errorf("budget %d: unexpected error: %v", budget, *sticky)
		}
	}
}

func TestSpillBufferLargeContent(t *testing.T) {
	// content much larger than budget, written in many small chunks like
	// real PDF generation does
	mgr, sticky := testSpoolManager(t, 1024)
	buf := newSpillBuffer(mgr, "doc.bin")

	var want bytes.Buffer
	for i := 0; i < 10000; i++ {
		chunk := fmt.Sprintf("line %d of pdf content\n", i)
		buf.WriteString(chunk)
		want.WriteString(chunk)
	}
	if !buf.spilled() {
		t.Fatal("large content did not spill")
	}
	if buf.Len() != want.Len() {
		t.Fatalf("Len: got %d, want %d", buf.Len(), want.Len())
	}
	if !bytes.Equal(buf.Bytes(), want.Bytes()) {
		t.Error("spilled content does not match expected content")
	}
	if *sticky != nil {
		t.Errorf("unexpected error: %v", *sticky)
	}
}

func TestSpillBufferRelease(t *testing.T) {
	mgr, _ := testSpoolManager(t, 8)
	buf := newSpillBuffer(mgr, "page-000001.bin")

	buf.WriteString("0123456789abcdef") // exceeds budget of 8: spills
	if !buf.spilled() {
		t.Fatal("expected spill")
	}
	spoolFile := filepath.Join(mgr.dir, buf.name)
	if _, err := os.Stat(spoolFile); err != nil {
		t.Fatalf("spool file missing before release: %v", err)
	}

	buf.release()
	if _, err := os.Stat(spoolFile); !os.IsNotExist(err) {
		t.Error("spool file still exists after release")
	}
}

func TestSpillBufferReleaseReturnsBudget(t *testing.T) {
	mgr, _ := testSpoolManager(t, 100)
	a := newSpillBuffer(mgr, "a.bin")
	b := newSpillBuffer(mgr, "b.bin")

	a.WriteString(strings.Repeat("a", 80))
	if mgr.used != 80 {
		t.Fatalf("used after first write: got %d, want 80", mgr.used)
	}
	a.release()
	if mgr.used != 0 {
		t.Fatalf("used after release: got %d, want 0", mgr.used)
	}
	// budget is free again, so b stays in memory
	b.WriteString(strings.Repeat("b", 80))
	if b.spilled() {
		t.Error("buffer spilled even though released budget should be available")
	}
}

func TestSpoolManagerCleanup(t *testing.T) {
	mgr, _ := testSpoolManager(t, 0)
	buf := newSpillBuffer(mgr, "doc.bin")
	buf.WriteString("data")

	dir := mgr.dir
	if dir == "" {
		t.Fatal("expected spool folder to exist")
	}
	mgr.cleanup()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("spool folder still exists after cleanup")
	}
	// cleanup must be idempotent
	mgr.cleanup()
	// and no new files may be created afterwards
	_, err := mgr.newFile("late.bin")
	if err == nil {
		t.Error("newFile after cleanup should fail")
	}
}

func TestSpoolManagerDiskFailure(t *testing.T) {
	mgr, sticky := testSpoolManager(t, 0)
	// make the spool root unwritable so folder creation fails
	mgr.root = filepath.Join(mgr.root, "no-perms")
	if err := os.MkdirAll(mgr.root, 0555); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() == 0 {
		t.Skip("running as root; permission checks are not enforced")
	}

	buf := newSpillBuffer(mgr, "doc.bin")
	buf.WriteString("this write must fail to reach disk")

	if *sticky == nil {
		t.Fatal("expected sticky error after disk failure")
	}
	// subsequent writes must not panic and the buffer reports empty content
	buf.WriteString("more")
	if buf.Bytes() != nil {
		t.Error("failed buffer should report nil content")
	}
}

func TestNewSpoolDocIDUnique(t *testing.T) {
	seen := make(map[string]bool)
	for i := 0; i < 100; i++ {
		id := newSpoolDocID()
		if seen[id] {
			t.Fatalf("duplicate doc id: %s", id)
		}
		seen[id] = true
		// must embed our own pid for the stale sweep
		pid, ok := spoolFolderPid(id)
		if !ok || pid != os.Getpid() {
			t.Fatalf("doc id %q does not embed pid %d", id, os.Getpid())
		}
	}
}

func TestSpoolFolderPid(t *testing.T) {
	tests := []struct {
		name string
		pid  int
		ok   bool
	}{
		{"p1234-1-a1b2c3d4", 1234, true},
		{"p999999-42-00000000", 999999, true},
		{"not-a-spool-folder", 0, false},
		{"p-1-abc", 0, false},
		{"pabc-1-abc", 0, false},
		{"", 0, false},
	}
	for _, tc := range tests {
		pid, ok := spoolFolderPid(tc.name)
		if pid != tc.pid || ok != tc.ok {
			t.Errorf("spoolFolderPid(%q): got (%d, %v), want (%d, %v)", tc.name, pid, ok, tc.pid, tc.ok)
		}
	}
}

func TestSweepStaleSpoolFolders(t *testing.T) {
	root, err := ioutil.TempDir("", "gofpdf-sweep-test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)

	// folder owned by a process that certainly does not exist (pid_max on
	// Linux is at most 2^22, and other systems use even smaller ranges)
	stale := filepath.Join(root, "p99999999-1-deadbeef")
	// folder owned by the current (live) process
	alive := filepath.Join(root, fmt.Sprintf("p%d-1-cafebabe", os.Getpid()))
	// folder not created by gofpdf at all
	foreign := filepath.Join(root, "user-data")
	for _, dir := range []string{stale, alive, foreign} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}

	sweepStaleSpoolFolders(root)

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Error("stale folder was not removed")
	}
	if _, err := os.Stat(alive); err != nil {
		t.Error("live process folder was wrongly removed")
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Error("foreign folder was wrongly removed")
	}
}

func TestSweepStaleSpoolFoldersMissingRoot(t *testing.T) {
	// must not panic or create anything
	sweepStaleSpoolFolders("/nonexistent/gofpdf/spool/root")
}
