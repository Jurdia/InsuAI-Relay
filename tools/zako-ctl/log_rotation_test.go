package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRotatingLogWriterCapsSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "zako.log")
	w, err := newRotatingLogWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	chunk := strings.Repeat("x", 1024*1024) + "\n"
	for i := 0; i < 10; i++ {
		if _, err := w.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + ".1"} {
		st, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if st.Size() > maxLogBytes+int64(len(chunk)) {
			t.Fatalf("%s too large: %d", p, st.Size())
		}
	}
}

func TestReadLogTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "zako.log")
	var sb strings.Builder
	for i := 0; i < 5000; i++ {
		sb.WriteString(strings.Repeat("a", 100) + "\n")
	}
	sb.WriteString("LASTLINE\n")
	if err := os.WriteFile(path, []byte(sb.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := readLogTail(path, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 4096 {
		t.Fatalf("tail too large: %d", len(b))
	}
	if !strings.HasSuffix(string(b), "LASTLINE\n") {
		t.Fatalf("tail missing last line")
	}
	if strings.HasPrefix(string(b), "aaa") && !strings.HasPrefix(string(b), strings.Repeat("a", 100)) {
		t.Fatalf("partial first line not dropped")
	}
}
