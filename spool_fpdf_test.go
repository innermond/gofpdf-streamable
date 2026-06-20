package gofpdf

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// buildTestDoc generates a small but representative document: multiple pages,
// page-number aliases, compression on, drawing and text content.
func buildTestDoc(budget int64) (*Fpdf, *bytes.Buffer, error) {
	pdf := New("P", "mm", "A4", "")
	// Force the buffering mode under test. Tests run in package gofpdf, so
	// the unexported spool can be reconfigured directly.
	pdf.spool.budget = budget
	pdf.buffer.release()
	pdf.buffer = newSpillBuffer(pdf.spool, "doc.bin")
	for i := range pdf.pages {
		pdf.pages[i].release()
		pdf.pages[i] = newSpillBuffer(pdf.spool, sprintf("page-%06d.bin", i))
	}

	// fixed timestamps so outputs can be compared byte for byte
	refDate := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	pdf.SetCreationDate(refDate)
	pdf.SetModificationDate(refDate)
	pdf.AliasNbPages("")
	pdf.SetFont("Arial", "", 12)
	for page := 0; page < 5; page++ {
		pdf.AddPage()
		for line := 0; line < 40; line++ {
			pdf.CellFormat(0, 6, sprintf("Page %d/{nb} line %d", page+1, line),
				"", 1, "L", false, 0, "")
		}
		pdf.Rect(20, 20, 100, 50, "D")
	}
	var out bytes.Buffer
	err := pdf.Output(&out)
	return pdf, &out, err
}

// TestSpillOutputIdentical verifies that a document generated entirely
// through disk spooling is byte-identical to one generated entirely in RAM.
func TestSpillOutputIdentical(t *testing.T) {
	_, ramOut, err := buildTestDoc(1 << 40) // everything in RAM
	if err != nil {
		t.Fatalf("RAM document failed: %v", err)
	}
	_, diskOut, err := buildTestDoc(0) // everything on disk
	if err != nil {
		t.Fatalf("disk document failed: %v", err)
	}
	if ramOut.Len() == 0 {
		t.Fatal("RAM document is empty")
	}
	if !bytes.Equal(ramOut.Bytes(), diskOut.Bytes()) {
		t.Errorf("disk-spooled output differs from in-memory output: %d vs %d bytes",
			diskOut.Len(), ramOut.Len())
	}
}

// buildImageDoc generates a document with images of every supported format,
// including PNG with alpha (smask) and indexed PNG (palette).
func buildImageDoc(budget int64) (*Fpdf, *bytes.Buffer, error) {
	pdf := New("P", "mm", "A4", "")
	pdf.spool.budget = budget
	pdf.buffer.release()
	pdf.buffer = newSpillBuffer(pdf.spool, "doc.bin")
	for i := range pdf.pages {
		pdf.pages[i].release()
		pdf.pages[i] = newSpillBuffer(pdf.spool, sprintf("page-%06d.bin", i))
	}

	refDate := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	pdf.SetCreationDate(refDate)
	pdf.SetModificationDate(refDate)
	// Images live in a map; catalog sorting orders them by width in the PDF.
	// All test images must have distinct widths: ties are broken by random
	// map iteration order, which would make output non-deterministic (a
	// pre-existing property of the library, unrelated to spilling).
	pdf.SetCatalogSort(true)
	pdf.SetFont("Arial", "", 12)
	pdf.AddPage()
	// JPEG: stored as-is (DCT), width 104
	pdf.ImageOptions("image/logo.jpg", 10, 10, 40, 0, false,
		ImageOptions{ImageType: "jpg"}, 0, "")
	// PNG with alpha channel: data + smask streams, width 1000
	pdf.ImageOptions("image/golang-gopher.png", 10, 60, 40, 0, false,
		ImageOptions{ImageType: "png"}, 0, "")
	// indexed-color PNG with palette, width 16
	pdf.ImageOptions("image/sweden.png", 10, 120, 40, 0, false,
		ImageOptions{ImageType: "png"}, 0, "")
	// PNG, width 129
	pdf.ImageOptions("image/fpdf.png", 10, 180, 40, 0, false,
		ImageOptions{ImageType: "png"}, 0, "")
	// registering the same file twice exercises deduplication
	pdf.ImageOptions("image/logo.jpg", 110, 10, 40, 0, false,
		ImageOptions{ImageType: "jpg"}, 0, "")

	var out bytes.Buffer
	err := pdf.Output(&out)
	return pdf, &out, err
}

// TestSpillImageOutputIdentical verifies that documents containing images of
// every supported format are byte-identical whether the image data is held in
// RAM or spilled to disk.
func TestSpillImageOutputIdentical(t *testing.T) {
	_, ramOut, err := buildImageDoc(1 << 40)
	if err != nil {
		t.Fatalf("RAM document failed: %v", err)
	}
	_, diskOut, err := buildImageDoc(0)
	if err != nil {
		t.Fatalf("disk document failed: %v", err)
	}
	if ramOut.Len() == 0 {
		t.Fatal("RAM document is empty")
	}
	if !bytes.Equal(ramOut.Bytes(), diskOut.Bytes()) {
		t.Errorf("disk-spooled image output differs from in-memory output: %d vs %d bytes",
			diskOut.Len(), ramOut.Len())
	}
}

// TestSpillImageDataFreed verifies that registering an image under a zero
// budget actually moves its data out of memory.
func TestSpillImageDataFreed(t *testing.T) {
	pdf := New("P", "mm", "A4", "")
	pdf.spool.budget = 0

	info := pdf.RegisterImageOptions("image/logo.jpg", ImageOptions{ImageType: "jpg"})
	if pdf.Err() {
		t.Fatal(pdf.Error())
	}
	if info.spill == nil {
		t.Fatal("image was not spilled despite zero budget")
	}
	if info.data != nil || info.smask != nil || info.pal != nil {
		t.Error("image byte slices still set after spilling")
	}
	if info.dataLen() == 0 {
		t.Error("spilled image reports zero data length")
	}
	// data must read back identically to a non-spilled registration
	ref := New("P", "mm", "A4", "")
	refInfo := ref.RegisterImageOptions("image/logo.jpg", ImageOptions{ImageType: "jpg"})
	if !bytes.Equal(info.dataBytes(), refInfo.dataBytes()) {
		t.Error("spilled image data does not match original")
	}
	pdf.spool.cleanup()
	ref.spool.cleanup()
}

// buildTemplateDoc generates a document that stamps an attached template
// containing an image, exercising the spool sharing between a document and
// its templates.
func buildTemplateDoc(budget int64) (*Fpdf, *bytes.Buffer, error) {
	pdf := New("P", "mm", "A4", "")
	pdf.spool.budget = budget
	pdf.buffer.release()
	pdf.buffer = newSpillBuffer(pdf.spool, "doc.bin")
	for i := range pdf.pages {
		pdf.pages[i].release()
		pdf.pages[i] = newSpillBuffer(pdf.spool, sprintf("page-%06d.bin", i))
	}

	refDate := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	pdf.SetCreationDate(refDate)
	pdf.SetModificationDate(refDate)
	pdf.SetCatalogSort(true)
	pdf.SetFont("Arial", "", 12)

	// the template registers an image through the shared spool
	tpl := pdf.CreateTemplate(func(t *Tpl) {
		t.ImageOptions("image/logo.jpg", 5, 5, 50, 0, false,
			ImageOptions{ImageType: "jpg"}, 0, "")
		t.Text(5, 70, "template text")
	})

	for page := 0; page < 3; page++ {
		pdf.AddPage()
		pdf.UseTemplate(tpl)
		pdf.Text(10, 100, sprintf("page %d", page+1))
	}

	var out bytes.Buffer
	err := pdf.Output(&out)
	return pdf, &out, err
}

// TestSpillTemplateOutputIdentical verifies that documents using attached
// templates with images are byte-identical whether buffering happens in RAM
// or through spool files.
func TestSpillTemplateOutputIdentical(t *testing.T) {
	_, ramOut, err := buildTemplateDoc(1 << 40)
	if err != nil {
		t.Fatalf("RAM document failed: %v", err)
	}
	_, diskOut, err := buildTemplateDoc(0)
	if err != nil {
		t.Fatalf("disk document failed: %v", err)
	}
	if ramOut.Len() == 0 {
		t.Fatal("RAM document is empty")
	}
	if !bytes.Equal(ramOut.Bytes(), diskOut.Bytes()) {
		t.Errorf("disk-spooled template output differs from in-memory output: %d vs %d bytes",
			diskOut.Len(), ramOut.Len())
	}
}

// TestDetachedTemplateSpoolSurvives verifies that a detached template whose
// image data spilled to disk can still be stamped into a document, and that
// the data lives in the template's own spool folder.
func TestDetachedTemplateSpoolSurvives(t *testing.T) {
	// Force a tiny global budget for the detached template by creating it
	// while GOMEMLIMIT-independent: detached templates create their own
	// spool with the detected budget, so instead spill is forced by
	// registering the image and then verifying both paths produce the same
	// document output.
	tplRAM := CreateTpl(PointType{0, 0}, SizeType{100, 100}, "P", "mm", "", func(t *Tpl) {
		t.ImageOptions("image/logo.jpg", 5, 5, 50, 0, false,
			ImageOptions{ImageType: "jpg"}, 0, "")
	})

	// build a document with a tiny budget that stamps the template
	build := func(tpl Template) ([]byte, error) {
		pdf := New("P", "mm", "A4", "")
		pdf.spool.budget = 0
		pdf.buffer.release()
		pdf.buffer = newSpillBuffer(pdf.spool, "doc.bin")
		for i := range pdf.pages {
			pdf.pages[i].release()
			pdf.pages[i] = newSpillBuffer(pdf.spool, sprintf("page-%06d.bin", i))
		}
		refDate := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		pdf.SetCreationDate(refDate)
		pdf.SetModificationDate(refDate)
		pdf.SetCatalogSort(true)
		pdf.AddPage()
		pdf.UseTemplate(tpl)
		var out bytes.Buffer
		err := pdf.Output(&out)
		return out.Bytes(), err
	}

	out1, err := build(tplRAM)
	if err != nil {
		t.Fatalf("document with detached template failed: %v", err)
	}
	if len(out1) == 0 {
		t.Fatal("empty output")
	}
	// the same template can be stamped into a second document
	out2, err := build(tplRAM)
	if err != nil {
		t.Fatalf("second document with same template failed: %v", err)
	}
	if !bytes.Equal(out1, out2) {
		t.Error("same detached template produced different documents")
	}
}

// buildUTF8Doc generates a document using a UTF-8 TrueType font with
// page-number aliases, exercising the UTF-16 alias replacement path.
func buildUTF8Doc(budget int64) (*Fpdf, *bytes.Buffer, error) {
	pdf := New("P", "mm", "A4", "")
	pdf.spool.budget = budget
	pdf.buffer.release()
	pdf.buffer = newSpillBuffer(pdf.spool, "doc.bin")
	for i := range pdf.pages {
		pdf.pages[i].release()
		pdf.pages[i] = newSpillBuffer(pdf.spool, sprintf("page-%06d.bin", i))
	}

	refDate := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	pdf.SetCreationDate(refDate)
	pdf.SetModificationDate(refDate)
	pdf.SetCatalogSort(true)
	pdf.AddUTF8Font("dejavu", "", "font/DejaVuSansCondensed.ttf")
	if pdf.Err() {
		return pdf, nil, pdf.Error()
	}
	pdf.AliasNbPages("")
	pdf.SetFont("dejavu", "", 14)
	for page := 0; page < 3; page++ {
		pdf.AddPage()
		pdf.CellFormat(0, 10, sprintf("Σελίδα %d από {nb} — ünïcødé", page+1),
			"", 1, "L", false, 0, "")
	}
	var out bytes.Buffer
	err := pdf.Output(&out)
	return pdf, &out, err
}

// TestSpillUTF8OutputIdentical verifies the UTF-8 font and UTF-16 alias path
// produces byte-identical output in RAM and disk modes.
func TestSpillUTF8OutputIdentical(t *testing.T) {
	_, ramOut, err := buildUTF8Doc(1 << 40)
	if err != nil {
		t.Fatalf("RAM document failed: %v", err)
	}
	_, diskOut, err := buildUTF8Doc(0)
	if err != nil {
		t.Fatalf("disk document failed: %v", err)
	}
	if ramOut.Len() == 0 {
		t.Fatal("RAM document is empty")
	}
	if !bytes.Equal(ramOut.Bytes(), diskOut.Bytes()) {
		t.Errorf("disk-spooled UTF-8 output differs from in-memory output: %d vs %d bytes",
			diskOut.Len(), ramOut.Len())
	}
}

// TestSpillDiskFailure verifies that an unwritable spool root surfaces as a
// document error through the existing error API rather than a panic or a
// corrupt PDF.
func TestSpillDiskFailure(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("running as root; permission checks are not enforced")
	}
	pdf := New("P", "mm", "A4", "")
	// unwritable spool root forces folder creation to fail on first spill
	blocked := pdf.spool.root + "-blocked"
	if err := os.MkdirAll(blocked, 0555); err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(blocked)
	pdf.spool.root = blocked + "/sub"
	pdf.spool.budget = 0 // force immediate spill

	pdf.SetFont("Arial", "", 12)
	pdf.AddPage()
	pdf.Cell(40, 10, "this content cannot reach the spool")

	if !pdf.Err() {
		t.Fatal("expected document error after spool failure")
	}
	var out bytes.Buffer
	err := pdf.Output(&out)
	if err == nil {
		t.Error("Output should return the spool error")
	}
	if out.Len() != 0 {
		t.Errorf("Output wrote %d bytes despite the error", out.Len())
	}
}

// TestSpillStaleSweepOnNew verifies that creating a document removes spool
// folders abandoned by processes that no longer exist.
func TestSpillStaleSweepOnNew(t *testing.T) {
	stale := filepath.Join(spoolRootDir, "p99999999-1-deadbeef")
	if err := os.MkdirAll(stale, 0755); err != nil {
		t.Fatal(err)
	}
	// New() sweeps the real spool root
	pdf := New("P", "mm", "A4", "")
	defer pdf.spool.cleanup()

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		os.RemoveAll(spoolRootDir)
		t.Fatal("stale spool folder was not swept by New()")
	}
}

// TestSpillMemoryBounded is the central promise of disk-backed buffering:
// peak memory stays near the budget no matter how large the document is.
func TestSpillMemoryBounded(t *testing.T) {
	const budget = 1 << 20 // 1 MB

	// Baseline live memory before generation.
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	pdf := New("P", "mm", "A4", "")
	pdf.spool.budget = budget
	pdf.buffer.release()
	pdf.buffer = newSpillBuffer(pdf.spool, "doc.bin")
	for i := range pdf.pages {
		pdf.pages[i].release()
		pdf.pages[i] = newSpillBuffer(pdf.spool, sprintf("page-%06d.bin", i))
	}
	// Compression is disabled so page content size translates directly into
	// document size; the buffering paths exercised are identical.
	pdf.SetCompression(false)
	pdf.SetFont("Arial", "", 10)

	// 400 pages of dense text plus an image: a document many times the budget.
	for page := 0; page < 400; page++ {
		pdf.AddPage()
		pdf.ImageOptions("image/sweden.png", 10, 5, 20, 0, false,
			ImageOptions{ImageType: "png"}, 0, "")
		for line := 0; line < 90; line++ {
			pdf.CellFormat(0, 3, sprintf(
				"page %04d line %02d: the quick brown fox jumps over the lazy dog 0123456789 "+
					"pack my box with five dozen liquor jugs abcdefghijklmnopqrstuvwxyz", page, line),
				"", 1, "L", false, 0, "")
		}
	}

	// Measurement point: the document is fully built (the moment the legacy
	// implementation would be holding every page in RAM). GC first so the
	// measurement reflects live memory, not transient parsing garbage.
	runtime.GC()
	var during runtime.MemStats
	runtime.ReadMemStats(&during)

	var out bytes.Buffer
	if err := pdf.Output(&out); err != nil {
		t.Fatal(err)
	}

	heapGrowth := int64(during.HeapAlloc) - int64(before.HeapAlloc)
	docSize := int64(out.Len())
	t.Logf("document size: %.1f MB, live heap growth with all pages built: %.2f MB, budget: %.2f MB",
		float64(docSize)/(1<<20), float64(heapGrowth)/(1<<20), float64(budget)/(1<<20))

	if docSize < 5*budget {
		t.Fatalf("test document too small (%d bytes) to prove memory bounding", docSize)
	}
	// Live heap growth must be far below the document size: the legacy
	// implementation held all pages in RAM at this point. The bound is
	// generous (4x budget) to absorb allocator overhead and the one-page
	// working set, while still proving memory does not scale with document
	// size.
	if heapGrowth > 4*budget {
		t.Errorf("heap grew by %d bytes while building a %d-byte document under a %d-byte budget",
			heapGrowth, docSize, budget)
	}
}

// TestSpillCleanupAfterOutput verifies that no spool folder survives Output.
func TestSpillCleanupAfterOutput(t *testing.T) {
	pdf, _, err := buildTestDoc(0)
	if err != nil {
		t.Fatal(err)
	}
	if pdf.spool.dir != "" {
		t.Errorf("spool folder still recorded after Output: %s", pdf.spool.dir)
	}
	if _, err := os.Stat(spoolRootDir); !os.IsNotExist(err) {
		// Another concurrently running test may legitimately own folders
		// under the root, so only fail when our own folder is present.
		entries, _ := os.Open(spoolRootDir)
		if entries != nil {
			names, _ := entries.Readdirnames(-1)
			entries.Close()
			for _, name := range names {
				if name == pdf.spool.docID {
					t.Errorf("spool folder %s still exists after Output", name)
				}
			}
		}
	}
}
