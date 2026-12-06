package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

func ReadPackageManifest(pkgPath string) (*Manifest, error) {
	f, err := os.Open(pkgPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readManifestFromReader(f)
}

func ReadEmbeddedManifest() (*Manifest, error) {
	return readManifestFromReader(bytes.NewReader(embeddedPackage))
}

func newDecompressReader(r io.Reader) (io.ReadCloser, error) {
	buf := make([]byte, 6)
	n, err := io.ReadFull(r, buf)
	if err != nil && n < 2 {
		return nil, fmt.Errorf("read header: %w", err)
	}
	combined := io.MultiReader(bytes.NewReader(buf[:n]), r)

	if n >= 4 && buf[0] == 0x28 && buf[1] == 0xB5 && buf[2] == 0x2F && buf[3] == 0xFD {
		dec, err := zstd.NewReader(combined)
		if err != nil {
			return nil, fmt.Errorf("zstd reader: %w", err)
		}
		return dec.IOReadCloser(), nil
	}

	if n >= 2 && buf[0] == 0x1F && buf[1] == 0x8B {
		return gzip.NewReader(combined)
	}

	if n >= 6 && buf[0] == 0xFD && buf[1] == 0x37 && buf[2] == 0x7A && buf[3] == 0x58 && buf[4] == 0x5A && buf[5] == 0x00 {
		xr, err := xz.NewReader(combined)
		if err != nil {
			return nil, fmt.Errorf("xz reader: %w", err)
		}
		return io.NopCloser(xr), nil
	}

	return nil, fmt.Errorf("unknown compression format (magic: %x)", buf[:n])
}

func readManifestFromReader(r io.Reader) (*Manifest, error) {
	dr, err := newDecompressReader(r)
	if err != nil {
		return nil, err
	}
	defer dr.Close()

	tr := tar.NewReader(dr)

	header, err := tr.Next()
	if err != nil {
		return nil, fmt.Errorf("read tar: %w", err)
	}

	if header.Name != ManifestName {
		return nil, fmt.Errorf("first entry is not %s, got %s", ManifestName, header.Name)
	}

	data := make([]byte, header.Size)
	if _, err := io.ReadFull(tr, data); err != nil {
		return nil, fmt.Errorf("read manifest data: %w", err)
	}

	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse manifest: %w", err)
	}

	return &m, nil
}

var errIncrementalVerify = errors.New("incremental update failed verification")

func Unpack(pkgPath, versionDir string) (*Manifest, error) {
	return unpackWithFallback(func() (io.ReadCloser, error) { return os.Open(pkgPath) }, versionDir)
}

func UnpackEmbedded(versionDir string) (*Manifest, error) {
	return unpackWithFallback(func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(embeddedPackage)), nil
	}, versionDir)
}

// unpackWithFallback rewrites only changed files when a previous install of
// the same version exists, and falls back to a clean extraction if the
// result does not verify.
func unpackWithFallback(open func() (io.ReadCloser, error), versionDir string) (*Manifest, error) {
	if installed, err := LoadManifest(filepath.Join(versionDir, ManifestName)); err == nil {
		m, err := unpackOnce(open, versionDir, installed)
		if !errors.Is(err, errIncrementalVerify) {
			return m, err
		}
		LogVerbose(fmt.Sprintf("%v, re-extracting everything", err))
	}
	return unpackOnce(open, versionDir, nil)
}

func unpackOnce(open func() (io.ReadCloser, error), versionDir string, installed *Manifest) (*Manifest, error) {
	r, err := open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return unpackFromReader(r, versionDir, installed)
}

// unchangedOnDisk reports whether rel can be skipped: the installed manifest
// records the same hash and size as the new one and the file still has that size.
func unchangedOnDisk(versionDir, rel string, installed, manifest *Manifest) bool {
	if installed == nil || manifest == nil {
		return false
	}
	newEntry, ok := manifest.Files[rel]
	if !ok || installed.Files[rel] != newEntry {
		return false
	}
	info, err := os.Stat(filepath.Join(versionDir, filepath.FromSlash(rel)))
	return err == nil && info.Size() == newEntry.Size
}

func unpackFromReader(r io.Reader, versionDir string, installed *Manifest) (*Manifest, error) {
	if _, err := os.Stat(versionDir); err == nil {
		if err := waitForVersionDirUnlocked(versionDir); err != nil {
			return nil, err
		}
		if installed == nil {
			fmt.Printf("Removing previous installation: %s\n", versionDir)
			if err := os.RemoveAll(versionDir); err != nil {
				return nil, fmt.Errorf("remove previous: %w", err)
			}
		}
	}

	if err := os.MkdirAll(versionDir, 0755); err != nil {
		return nil, fmt.Errorf("create version dir: %w", err)
	}

	dr, err := newDecompressReader(r)
	if err != nil {
		return nil, err
	}
	defer dr.Close()

	tr := tar.NewReader(dr)

	var manifest *Manifest
	fileCount, skipped := 0, 0

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar entry: %w", err)
		}

		if header.Name == ManifestName {
			data := make([]byte, header.Size)
			if _, err := io.ReadFull(tr, data); err != nil {
				return nil, fmt.Errorf("read manifest: %w", err)
			}
			var m Manifest
			if err := json.Unmarshal(data, &m); err != nil {
				return nil, fmt.Errorf("parse manifest: %w", err)
			}
			manifest = &m
			continue
		}

		target := filepath.Join(versionDir, filepath.FromSlash(header.Name))

		cleanTarget := filepath.Clean(target)
		cleanBase := filepath.Clean(versionDir) + string(os.PathSeparator)
		if !strings.HasPrefix(cleanTarget, cleanBase) && cleanTarget != filepath.Clean(versionDir) {
			return nil, fmt.Errorf("unsafe path in package: %s", header.Name)
		}

		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return nil, fmt.Errorf("mkdir %s: %w", header.Name, err)
			}
		case tar.TypeReg:
			if unchangedOnDisk(versionDir, header.Name, installed, manifest) {
				skipped++
				continue
			}
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return nil, err
			}

			outFile, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(header.Mode))
			if err != nil {
				return nil, fmt.Errorf("create %s: %w", header.Name, err)
			}

			written, err := io.Copy(outFile, io.LimitReader(tr, header.Size))
			outFile.Close()
			if err != nil {
				return nil, fmt.Errorf("write %s: %w", header.Name, err)
			}
			if written != header.Size {
				return nil, fmt.Errorf("short write %s: got %d, expected %d", header.Name, written, header.Size)
			}

			if !header.ModTime.IsZero() {
				_ = os.Chtimes(target, header.ModTime, header.ModTime)
			}

			fileCount++
		}
	}

	if manifest == nil {
		os.RemoveAll(versionDir)
		return nil, fmt.Errorf("package missing %s", ManifestName)
	}

	if installed != nil {
		for rel := range installed.Files {
			if _, ok := manifest.Files[rel]; !ok {
				os.Remove(filepath.Join(versionDir, filepath.FromSlash(rel)))
			}
		}
	}

	if err := manifest.Save(filepath.Join(versionDir, ManifestName)); err != nil {
		os.RemoveAll(versionDir)
		return nil, fmt.Errorf("save manifest: %w", err)
	}

	mismatches, err := manifest.Verify(versionDir)
	if err == nil && len(mismatches) > 0 {
		err = fmt.Errorf("hash mismatch for %d file(s): %s", len(mismatches), strings.Join(mismatches[:min(len(mismatches), 5)], ", "))
	}
	if err != nil {
		os.RemoveAll(versionDir)
		if installed != nil {
			return nil, fmt.Errorf("%w: %v", errIncrementalVerify, err)
		}
		return nil, fmt.Errorf("verification error: %w", err)
	}

	fmt.Printf("Extracted %d files (%d unchanged), all hashes verified\n", fileCount, skipped)
	return manifest, nil
}

func waitForVersionDirUnlocked(versionDir string) error {
	for {
		locked, err := detectLockedFiles(versionDir)
		if err != nil {
			return fmt.Errorf("check locked files: %w", err)
		}
		if len(locked) == 0 {
			return nil
		}

		display := lockedExecutables(locked)
		if len(display) == 0 {
			display = locked
		}
		shown := display[:min(len(display), 10)]
		message := fmt.Sprintf(T(MsgFilesLocked), strings.Join(shown, "\n"))
		title := fmt.Sprintf(T(MsgRetryTitle), filepath.Base(versionDir))

		if IsTerminal() {
			fmt.Fprintln(os.Stderr, message)
		}

		if !ShowRetryDialog(title, message) {
			return fmt.Errorf("files locked: %s", strings.Join(locked, ", "))
		}
	}
}

func lockedExecutables(paths []string) []string {
	var exes []string
	for _, p := range paths {
		if strings.EqualFold(filepath.Ext(p), ".exe") {
			exes = append(exes, p)
		}
	}
	return exes
}
