package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUnpackBasic(t *testing.T) {
	srcDir := t.TempDir()
	createMockAppDir(t, srcDir)

	outputPath := filepath.Join(t.TempDir(), "test.kbpkg")
	if err := Pack(srcDir, outputPath, "KeyBridge", "3.0.0", "amd64", "KeyBridge.exe", ""); err != nil {
		t.Fatal(err)
	}

	versionDir := filepath.Join(t.TempDir(), "app", "3.0.0")
	manifest, err := Unpack(outputPath, versionDir)
	if err != nil {
		t.Fatalf("Unpack failed: %v", err)
	}

	if manifest.Version != "3.0.0" {
		t.Errorf("version = %q, want %q", manifest.Version, "3.0.0")
	}

	expectedFiles := []string{
		"KeyBridge.exe",
		"resources/app.asar",
		"resources/icon.png",
		"locales/en-US.pak",
		ManifestName,
	}

	for _, f := range expectedFiles {
		p := filepath.Join(versionDir, filepath.FromSlash(f))
		if _, err := os.Stat(p); err != nil {
			t.Errorf("file not extracted: %s (%v)", f, err)
		}
	}
}

func TestUnpackAndVerify(t *testing.T) {
	srcDir := t.TempDir()
	createMockAppDir(t, srcDir)

	outputPath := filepath.Join(t.TempDir(), "test.kbpkg")
	if err := Pack(srcDir, outputPath, "KeyBridge", "1.0.0", "amd64", "KeyBridge.exe", ""); err != nil {
		t.Fatal(err)
	}

	versionDir := filepath.Join(t.TempDir(), "app", "1.0.0")
	manifest, err := Unpack(outputPath, versionDir)
	if err != nil {
		t.Fatal(err)
	}

	mismatches, err := manifest.Verify(versionDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(mismatches) != 0 {
		t.Fatalf("post-unpack verification failed: %v", mismatches)
	}
}

func TestUnpackRemovesPreviousInstall(t *testing.T) {
	srcDir := t.TempDir()
	createMockAppDir(t, srcDir)

	outputPath := filepath.Join(t.TempDir(), "test.kbpkg")
	if err := Pack(srcDir, outputPath, "KeyBridge", "1.0.0", "amd64", "KeyBridge.exe", ""); err != nil {
		t.Fatal(err)
	}

	versionDir := filepath.Join(t.TempDir(), "app", "1.0.0")

	// Create a stale file that should be removed
	staleFile := filepath.Join(versionDir, "stale.dat")
	os.MkdirAll(versionDir, 0755)
	os.WriteFile(staleFile, []byte("old"), 0644)

	_, err := Unpack(outputPath, versionDir)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(staleFile); err == nil {
		t.Error("stale file should have been removed")
	}
}

func TestUnpackRejectsTamperedPackage(t *testing.T) {
	srcDir := t.TempDir()
	createMockAppDir(t, srcDir)

	outputPath := filepath.Join(t.TempDir(), "test.kbpkg")
	if err := Pack(srcDir, outputPath, "KeyBridge", "1.0.0", "amd64", "KeyBridge.exe", ""); err != nil {
		t.Fatal(err)
	}

	versionDir := filepath.Join(t.TempDir(), "app", "1.0.0")
	manifest, err := Unpack(outputPath, versionDir)
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, versionDir, "KeyBridge.exe", "TAMPERED")

	mismatches, err := manifest.Verify(versionDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(mismatches) == 0 {
		t.Fatal("tampered file should be detected")
	}
}

func TestUnpackSameVersionRewritesOnlyChangedFiles(t *testing.T) {
	srcDir := t.TempDir()
	createMockAppDir(t, srcDir)
	writeTestFile(t, srcDir, "obsolete.dat", "old only")
	oldPkg := filepath.Join(t.TempDir(), "old.kbpkg")
	if err := Pack(srcDir, oldPkg, "KeyBridge", "1.0.0", "amd64", "KeyBridge.exe", ""); err != nil {
		t.Fatal(err)
	}
	versionDir := filepath.Join(t.TempDir(), "app", "1.0.0")
	if _, err := Unpack(oldPkg, versionDir); err != nil {
		t.Fatal(err)
	}

	untouched := filepath.Join(versionDir, "locales", "en-US.pak")
	past := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(untouched, past, past); err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, srcDir, "resources/app.asar", "asar archive data v2")
	os.Remove(filepath.Join(srcDir, "obsolete.dat"))
	newPkg := filepath.Join(t.TempDir(), "new.kbpkg")
	if err := Pack(srcDir, newPkg, "KeyBridge", "1.0.0", "amd64", "KeyBridge.exe", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := Unpack(newPkg, versionDir); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(versionDir, "resources", "app.asar"))
	if err != nil || string(got) != "asar archive data v2" {
		t.Fatalf("changed file not rewritten: %q %v", got, err)
	}
	if info, err := os.Stat(untouched); err != nil || !info.ModTime().Equal(past) {
		t.Errorf("unchanged file was rewritten (mtime %v)", info.ModTime())
	}
	if _, err := os.Stat(filepath.Join(versionDir, "obsolete.dat")); !os.IsNotExist(err) {
		t.Errorf("file dropped from the package should be removed, stat err = %v", err)
	}
}

func TestUnpackSameVersionFallsBackOnSameSizeCorruption(t *testing.T) {
	srcDir := t.TempDir()
	createMockAppDir(t, srcDir)
	pkg := filepath.Join(t.TempDir(), "test.kbpkg")
	if err := Pack(srcDir, pkg, "KeyBridge", "1.0.0", "amd64", "KeyBridge.exe", ""); err != nil {
		t.Fatal(err)
	}
	versionDir := filepath.Join(t.TempDir(), "app", "1.0.0")
	if _, err := Unpack(pkg, versionDir); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, versionDir, "locales/en-US.pak", "LOCALE PACK")

	manifest, err := Unpack(pkg, versionDir)
	if err != nil {
		t.Fatalf("fallback to full extraction failed: %v", err)
	}
	if mismatches, err := manifest.Verify(versionDir); err != nil || len(mismatches) != 0 {
		t.Fatalf("after fallback: mismatches=%v err=%v", mismatches, err)
	}
}

func TestReadPackageManifestInvalidFile(t *testing.T) {
	tmpFile := filepath.Join(t.TempDir(), "invalid.kbpkg")
	os.WriteFile(tmpFile, []byte("not a tar.gz"), 0644)

	_, err := ReadPackageManifest(tmpFile)
	if err == nil {
		t.Fatal("expected error for invalid package file")
	}
}
