package deploy

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractArchiveSkipsPAXHeaders(t *testing.T) {
	var buffer bytes.Buffer
	writer := tar.NewWriter(&buffer)
	if err := writer.WriteHeader(&tar.Header{
		Name:       "pax_global_header",
		Typeflag:   tar.TypeXGlobalHeader,
		Format:     tar.FormatPAX,
		PAXRecords: map[string]string{"comment": "0123456789abcdef"},
	}); err != nil {
		t.Fatalf("write global header: %v", err)
	}
	content := []byte("hello\n")
	if err := writer.WriteHeader(&tar.Header{
		Name:     "nested/file.txt",
		Typeflag: tar.TypeReg,
		Mode:     0o644,
		Size:     int64(len(content)),
	}); err != nil {
		t.Fatalf("write file header: %v", err)
	}
	if _, err := writer.Write(content); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close archive: %v", err)
	}

	root := t.TempDir()
	if err := extractArchive(buffer.Bytes(), root); err != nil {
		t.Fatalf("extract archive: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(root, "nested", "file.txt"))
	if err != nil {
		t.Fatalf("read extracted file: %v", err)
	}
	if string(got) != string(content) {
		t.Fatalf("unexpected content %q", got)
	}
	if _, err := os.Stat(filepath.Join(root, "pax_global_header")); !os.IsNotExist(err) {
		t.Fatalf("pax metadata must not be extracted: %v", err)
	}
}
