package app

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestComputeFileHash(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "test.txt")
	content := []byte("hello world")
	if err := os.WriteFile(f, content, 0644); err != nil {
		t.Fatal(err)
	}

	hash, err := ComputeFileHash(f)
	if err != nil {
		t.Fatal(err)
	}

	if len(hash) != 16 {
		t.Fatalf("expected 16-char hex hash, got %d chars", len(hash))
	}

	expected := "45ab6734b21e6968"
	if hash != expected {
		t.Fatalf("hash mismatch:\n  got:  %s\n  want: %s", hash, expected)
	}
}

func TestComputeFileHashNonexistent(t *testing.T) {
	_, err := ComputeFileHash("/nonexistent/file.txt")
	if err == nil {
		t.Fatal("expected error for nonexistent file")
	}
}

func TestGenerateManifest(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "app.exe", "binary content")
	writeTestFile(t, dir, "resources/app.asar", "asar content")
	writeTestFile(t, dir, "locales/en.pak", "locale data")

	manifest, err := GenerateManifest(dir, "TestApp", "1.0.0", "amd64", "app.exe", "")
	if err != nil {
		t.Fatal(err)
	}

	if manifest.AppName != "TestApp" {
		t.Errorf("appName = %q, want %q", manifest.AppName, "TestApp")
	}
	if manifest.Version != "1.0.0" {
		t.Errorf("version = %q, want %q", manifest.Version, "1.0.0")
	}
	if manifest.Exe != "app.exe" {
		t.Errorf("exe = %q, want %q", manifest.Exe, "app.exe")
	}
	if len(manifest.Files) != 3 {
		t.Fatalf("files count = %d, want 3", len(manifest.Files))
	}

	for _, name := range []string{"app.exe", "resources/app.asar", "locales/en.pak"} {
		entry, ok := manifest.Files[name]
		if !ok {
			t.Errorf("missing file in manifest: %s", name)
			continue
		}
		info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if entry.Size != info.Size() {
			t.Errorf("file %q size = %d, want %d", name, entry.Size, info.Size())
		}
	}

	if manifest.Timestamp == "" {
		t.Error("timestamp is empty")
	}
}

func TestManifestSaveLoad(t *testing.T) {
	dir := t.TempDir()

	original := &Manifest{
		AppName:   "MyApp",
		Version:   "2.0.0",
		Arch:      "arm64",
		Exe:       "MyApp.exe",
		Timestamp: "2026-01-01T00:00:00Z",
		Files: map[string]FileEntry{
			"MyApp.exe":          {Hash: "abc123", Size: 12},
			"resources/app.asar": {Hash: "def456", Size: 34},
		},
	}

	path := filepath.Join(dir, ManifestName)
	if err := original.Save(path); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadManifest(path)
	if err != nil {
		t.Fatal(err)
	}

	if loaded.AppName != original.AppName {
		t.Errorf("appName mismatch: %q vs %q", loaded.AppName, original.AppName)
	}
	if loaded.Version != original.Version {
		t.Errorf("version mismatch: %q vs %q", loaded.Version, original.Version)
	}
	if loaded.Arch != original.Arch {
		t.Errorf("arch mismatch: %q vs %q", loaded.Arch, original.Arch)
	}
	if loaded.Exe != original.Exe {
		t.Errorf("exe mismatch: %q vs %q", loaded.Exe, original.Exe)
	}
	if len(loaded.Files) != len(original.Files) {
		t.Fatalf("files count mismatch: %d vs %d", len(loaded.Files), len(original.Files))
	}
	for k, v := range original.Files {
		if loaded.Files[k] != v {
			t.Errorf("file %q entry mismatch: %#v vs %#v", k, loaded.Files[k], v)
		}
	}
}

func TestManifestVerify(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "aaa")
	writeTestFile(t, dir, "b.txt", "bbb")

	manifest, err := GenerateManifest(dir, "TestApp", "1.0.0", "amd64", "a.txt", "")
	if err != nil {
		t.Fatal(err)
	}

	mismatches, err := manifest.Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(mismatches) != 0 {
		t.Fatalf("unexpected mismatches: %v", mismatches)
	}
}

func TestManifestQuickVerify(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(dir string)
		want   bool
	}{
		{"intact", func(string) {}, true},
		{"missing file", func(dir string) { os.Remove(filepath.Join(dir, "res", "app.asar")) }, false},
		{"size changed", func(dir string) { writeTestFile(t, dir, "res/app.asar", "asar-longer") }, false},
		{"exe tampered same size", func(dir string) { writeTestFile(t, dir, "app.exe", "EXE") }, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, dir, "app.exe", "exe")
			writeTestFile(t, dir, "res/app.asar", "asar")
			manifest, err := GenerateManifest(dir, "TestApp", "1.0.0", "amd64", "app.exe", "")
			if err != nil {
				t.Fatal(err)
			}

			tc.mutate(dir)

			ok, err := manifest.verifyQuick(dir)
			if err != nil {
				t.Fatal(err)
			}
			if ok != tc.want {
				t.Errorf("verifyQuick = %v, want %v", ok, tc.want)
			}
		})
	}
}

func TestVerifyForLaunchModes(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "app.exe", "exe")
	writeTestFile(t, dir, "res/app.asar", "asar")
	manifest, err := GenerateManifest(dir, "TestApp", "1.0.0", "amd64", "app.exe", "")
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, dir, "res/app.asar", "ASAR")

	if ok, _ := manifest.VerifyForLaunch(dir); ok {
		t.Error("default (full) mode must detect same-size corruption")
	}
	manifest.QuickVerify = true
	if ok, err := manifest.VerifyForLaunch(dir); err != nil || !ok {
		t.Errorf("quick mode should accept same-size non-exe change, got ok=%v err=%v", ok, err)
	}
}

func TestManifestVerifyDetectsTamper(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "original")

	manifest, err := GenerateManifest(dir, "TestApp", "1.0.0", "amd64", "a.txt", "")
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, dir, "a.txt", "tampered")

	mismatches, err := manifest.Verify(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(mismatches) != 1 {
		t.Fatalf("expected 1 mismatch, got %d: %v", len(mismatches), mismatches)
	}
	if mismatches[0] != "a.txt" {
		t.Errorf("mismatch file = %q, want %q", mismatches[0], "a.txt")
	}
}

func TestVerifyEntryChecksSizeAndHash(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "same")

	hash, err := ComputeFileHash(filepath.Join(dir, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}

	ok, err := verifyEntry(dir, "a.txt", FileEntry{Hash: hash, Size: 4})
	if err != nil || !ok {
		t.Fatalf("expected valid entry: ok=%v err=%v", ok, err)
	}

	ok, err = verifyEntry(dir, "a.txt", FileEntry{Hash: hash, Size: 5})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("size mismatch should not verify")
	}

	writeTestFile(t, dir, "a.txt", "diff")
	ok, err = verifyEntry(dir, "a.txt", FileEntry{Hash: hash, Size: 4})
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("same-size hash mismatch should not verify")
	}
}

func TestManifestVerifyMissingFile(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "a.txt", "aaa")

	manifest, err := GenerateManifest(dir, "TestApp", "1.0.0", "amd64", "a.txt", "")
	if err != nil {
		t.Fatal(err)
	}

	os.Remove(filepath.Join(dir, "a.txt"))

	_, err = manifest.Verify(dir)
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func baseManifest() *Manifest {
	return &Manifest{
		AppName:     "MyApp",
		Version:     "1.0.0",
		Arch:        "amd64",
		Exe:         "MyApp.exe",
		Splash:      "_splash.png",
		SplashMinMs: 1500,
		Timestamp:   "2026-01-01T00:00:00Z",
		Files: map[string]FileEntry{
			"MyApp.exe":          {Hash: "aaaaaaaaaaaaaaaa", Size: 100},
			"resources/app.asar": {Hash: "bbbbbbbbbbbbbbbb", Size: 200},
		},
	}
}

func TestEqualForInstallIdentical(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	if !a.EqualForInstall(b) {
		t.Fatal("identical manifests should be equal for install")
	}
}

func TestEqualForInstallIgnoresTimestamp(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.Timestamp = "2099-12-31T23:59:59Z"
	if !a.EqualForInstall(b) {
		t.Fatal("timestamp difference must be ignored")
	}
}

func TestEqualForInstallDetectsContentChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.Files["MyApp.exe"] = FileEntry{Hash: "cccccccccccccccc", Size: 100}
	if a.EqualForInstall(b) {
		t.Fatal("changed file hash must break equality")
	}
}

func TestEqualForInstallDetectsSizeChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	entry := b.Files["MyApp.exe"]
	entry.Size = 999
	b.Files["MyApp.exe"] = entry
	if a.EqualForInstall(b) {
		t.Fatal("changed file size must break equality")
	}
}

func TestEqualForInstallDetectsExeChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.Exe = "Renamed.exe"
	if a.EqualForInstall(b) {
		t.Fatal("changed Exe must break equality")
	}
}

func TestEqualForInstallDetectsSplashChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.Splash = "_splash.gif"
	if a.EqualForInstall(b) {
		t.Fatal("changed Splash must break equality")
	}
}

func TestEqualForInstallDetectsSplashMinMsChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.SplashMinMs = 3000
	if a.EqualForInstall(b) {
		t.Fatal("changed SplashMinMs must break equality")
	}
}

func TestEqualForInstallDetectsLenientLockDetectChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.LenientLockDetect = true
	if a.EqualForInstall(b) {
		t.Fatal("changed LenientLockDetect must break equality so the new mode takes effect")
	}
}

func TestEqualForInstallDetectsQuickVerifyChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.QuickVerify = true
	if a.EqualForInstall(b) {
		t.Fatal("changed QuickVerify must break equality so the new mode takes effect")
	}
}

func TestEqualForInstallDetectsAppNameChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.AppName = "OtherApp"
	if a.EqualForInstall(b) {
		t.Fatal("changed AppName must break equality")
	}
}

func TestEqualForInstallDetectsVersionChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.Version = "2.0.0"
	if a.EqualForInstall(b) {
		t.Fatal("changed Version must break equality")
	}
}

func TestEqualForInstallDetectsArchChange(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.Arch = "arm64"
	if a.EqualForInstall(b) {
		t.Fatal("changed Arch must break equality")
	}
}

func TestEqualForInstallDetectsAddedFile(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	b.Files["new.dll"] = FileEntry{Hash: "dddddddddddddddd", Size: 50}
	if a.EqualForInstall(b) {
		t.Fatal("extra file must break equality")
	}
}

func TestEqualForInstallDetectsRemovedFile(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	delete(b.Files, "resources/app.asar")
	if a.EqualForInstall(b) {
		t.Fatal("removed file must break equality")
	}
}

func TestEqualForInstallDetectsRenamedFile(t *testing.T) {
	a := baseManifest()
	b := baseManifest()
	entry := b.Files["resources/app.asar"]
	delete(b.Files, "resources/app.asar")
	b.Files["resources/renamed.asar"] = entry
	if a.EqualForInstall(b) {
		t.Fatal("renamed file (same hash, different path) must break equality")
	}
}

func TestEqualForInstallNilHandling(t *testing.T) {
	var nilM *Manifest
	if !nilM.EqualForInstall(nil) {
		t.Fatal("nil vs nil should be equal")
	}
	if nilM.EqualForInstall(baseManifest()) {
		t.Fatal("nil vs non-nil should not be equal")
	}
	if baseManifest().EqualForInstall(nil) {
		t.Fatal("non-nil vs nil should not be equal")
	}
}

func TestEqualForInstallRebuildScenario(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "MyApp.exe", "v1 binary content")
	writeTestFile(t, dir, "resources/app.asar", "v1 asar bytes")

	first, err := GenerateManifest(dir, "MyApp", "1.0.0", "amd64", "MyApp.exe", "")
	if err != nil {
		t.Fatal(err)
	}

	writeTestFile(t, dir, "resources/app.asar", "v2 asar bytes - script changed")

	second, err := GenerateManifest(dir, "MyApp", "1.0.0", "amd64", "MyApp.exe", "")
	if err != nil {
		t.Fatal(err)
	}

	if first.EqualForInstall(second) {
		t.Fatal("rebuild with same version but changed script must NOT be equal — this is the bug we are fixing")
	}
}

func TestManifestVerifySingle(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "good.txt", "good")
	writeTestFile(t, dir, "bad.txt", "original")

	manifest, err := GenerateManifest(dir, "TestApp", "1.0.0", "amd64", "good.txt", "")
	if err != nil {
		t.Fatal(err)
	}

	ok, err := manifest.VerifySingle(dir, "good.txt")
	if err != nil || !ok {
		t.Fatalf("good.txt should verify: ok=%v err=%v", ok, err)
	}

	ok, err = manifest.VerifySingle(dir, "nonexistent.txt")
	if err == nil {
		t.Fatal("expected error for file not in manifest")
	}

	writeTestFile(t, dir, "bad.txt", "tampered")
	ok, err = manifest.VerifySingle(dir, "bad.txt")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("tampered file should not verify")
	}
}
