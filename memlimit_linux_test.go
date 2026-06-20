package gofpdf

import (
	"io/ioutil"
	"os"
	"path/filepath"
	"testing"
)

func TestProcMeminfoAvailable(t *testing.T) {
	dir, err := ioutil.TempDir("", "gofpdf-memlimit")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)

	tests := []struct {
		name    string
		content string
		want    int64
	}{
		{
			name: "MemAvailable present",
			content: "MemTotal:       16384000 kB\n" +
				"MemFree:         1024000 kB\n" +
				"MemAvailable:    8192000 kB\n" +
				"Buffers:          512000 kB\n" +
				"Cached:          2048000 kB\n",
			want: 8192000 << 10,
		},
		{
			name: "MemAvailable absent, classic fallback",
			content: "MemTotal:       16384000 kB\n" +
				"MemFree:         1024000 kB\n" +
				"Buffers:          512000 kB\n" +
				"Cached:          2048000 kB\n",
			want: (1024000 + 512000 + 2048000) << 10,
		},
		{
			name:    "empty file",
			content: "",
			want:    0,
		},
		{
			name:    "malformed lines ignored",
			content: "garbage\nMemAvailable: notanumber kB\nMemFree: 1000 kB\n",
			want:    1000 << 10,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, "meminfo")
			if err := ioutil.WriteFile(path, []byte(tc.content), 0644); err != nil {
				t.Fatal(err)
			}
			got := procMeminfoAvailable(path)
			if got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestProcMeminfoAvailableMissingFile(t *testing.T) {
	if got := procMeminfoAvailable("/nonexistent/gofpdf/meminfo"); got != 0 {
		t.Errorf("missing file: got %d, want 0", got)
	}
}

func TestCgroupMemoryLimit(t *testing.T) {
	tests := []struct {
		name string
		v2   string // contents of memory.max; empty means absent
		v1   string // contents of memory/memory.limit_in_bytes; empty means absent
		want int64
	}{
		{name: "v2 limit set", v2: "536870912\n", want: 536870912},
		{name: "v2 no limit", v2: "max\n", want: 0},
		{name: "v1 limit set", v1: "268435456\n", want: 268435456},
		{name: "v1 unset (huge value)", v1: "9223372036854771712\n", want: 0},
		{name: "v2 preferred over v1", v2: "536870912\n", v1: "268435456\n", want: 536870912},
		{name: "no cgroup files", want: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root, err := ioutil.TempDir("", "gofpdf-cgroup")
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(root)

			if tc.v2 != "" {
				if err := ioutil.WriteFile(filepath.Join(root, "memory.max"), []byte(tc.v2), 0644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.v1 != "" {
				if err := os.MkdirAll(filepath.Join(root, "memory"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := ioutil.WriteFile(filepath.Join(root, "memory", "memory.limit_in_bytes"), []byte(tc.v1), 0644); err != nil {
					t.Fatal(err)
				}
			}
			got := cgroupMemoryLimit(root)
			if got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}
