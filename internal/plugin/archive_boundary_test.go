package plugin

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func securityZIP(t *testing.T, name string, declared uint64) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "fixture.zip"))
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	if declared != 0 {
		_, err = writer.CreateRaw(&zip.FileHeader{Name: name, Method: zip.Store, UncompressedSize64: declared})
	} else {
		var out interface{ Write([]byte) (int, error) }
		out, err = writer.Create(name)
		if err == nil {
			_, err = out.Write([]byte("fixture"))
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	return file.Name()
}
func TestSecurityZIPRejectsUnsignedSizeOverflow(t *testing.T) {
	archive := securityZIP(t, "large.txt", uint64(1)<<63)
	for name, extract := range map[string]func(string, string) error{"legacy": extractZip, "source": extractPluginZip} {
		t.Run(name, func(t *testing.T) {
			if err := extract(archive, t.TempDir()); err == nil {
				t.Fatal("accepted an uncompressed size that overflows int64")
			}
		})
	}
}
func TestSecurityZIPCannotFollowPreexistingExternalDirectory(t *testing.T) {
	archive := securityZIP(t, "linked/file.txt", 0)
	for name, extract := range map[string]func(string, string) error{"legacy": extractZip, "source": extractPluginZip} {
		t.Run(name, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
				t.Skipf("symlink fixture unavailable: %v", err)
			}
			err := extract(archive, root)
			if err == nil {
				t.Error("extraction accepted an external directory link")
			}
			if _, statErr := os.Stat(filepath.Join(outside, "file.txt")); !os.IsNotExist(statErr) {
				t.Error("extraction wrote outside its destination")
			}
		})
	}
}

func securityTarGz(t *testing.T, name string, content string) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "fixture.tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: name, Mode: 0o600, Size: int64(len(content)), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return file.Name()
}

func TestExtractPluginTarGzNormalAndTraversal(t *testing.T) {
	if got := inferPluginSourceType("plugin.tar.gz"); got != "archive" {
		t.Fatalf("inferPluginSourceType(.tar.gz) = %q, want archive", got)
	}
	if got := inferPluginSourceType("plugin.tgz"); got != "archive" {
		t.Fatalf("inferPluginSourceType(.tgz) = %q, want archive", got)
	}

	okArchive := securityTarGz(t, "plugin.json", `{"name":"demo"}`)
	dest := t.TempDir()
	if err := extractPluginTarGz(okArchive, dest); err != nil {
		t.Fatalf("extractPluginTarGz valid archive failed: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "plugin.json")); err != nil || string(data) != `{"name":"demo"}` {
		t.Fatalf("extracted content mismatch: %q %v", string(data), err)
	}

	// 兼容标准 tar -czf pkg.tar.gz -C src . 生成的 ./ 根目录条目与 ./ 前缀。
	dotArchive := filepath.Join(t.TempDir(), "dot.tar.gz")
	f, err := os.Create(dotArchive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "./", Mode: 0o700, Typeflag: tar.TypeDir}); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"name":"dot-demo"}`)
	if err := tw.WriteHeader(&tar.Header{Name: "./plugin.json", Mode: 0o600, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	dotDest := t.TempDir()
	if err := extractPluginTarGz(dotArchive, dotDest); err != nil {
		t.Fatalf("extractPluginTarGz ./ archive failed: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dotDest, "plugin.json")); err != nil || string(data) != `{"name":"dot-demo"}` {
		t.Fatalf("extracted ./ content mismatch: %q %v", string(data), err)
	}

	for _, badName := range []string{"../escape.txt", "./../escape.txt"} {
		badArchive := securityTarGz(t, badName, "nope")
		if err := extractPluginTarGz(badArchive, t.TempDir()); err == nil {
			t.Fatalf("extractPluginTarGz accepted path traversal entry %q", badName)
		}
	}
}
