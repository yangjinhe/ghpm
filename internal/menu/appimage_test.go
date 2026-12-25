package menu

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestReadAppImageRejectsNonAppImage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fake.AppImage")
	if err := os.WriteFile(path, []byte("not an appimage"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := ReadAppImage(path); ok {
		t.Error("non-AppImage accepted")
	}
	if _, ok := ReadAppImage(filepath.Join(t.TempDir(), "missing")); ok {
		t.Error("missing file accepted")
	}
}

func TestReadAppImageIconFromFS(t *testing.T) {
	png := "\x89PNG\r\n\x1a\nicon-bytes"
	fsys := fstest.MapFS{
		"FlClash.desktop": {Data: []byte("[Desktop Entry]\nName=FlClash\nIcon=FlClash\n")},
		"FlClash.png":     {Data: []byte(png)},
		"other.txt":       {Data: []byte("x")},
	}
	de := DesktopEntry{Name: "FlClash", Icon: "FlClash"}
	data, name, err := readAppImageIcon(fsys, de, "flclash")
	if err != nil {
		t.Fatal(err)
	}
	if name != "FlClash.png" || string(data) != png {
		t.Errorf("icon = %q %q", name, data)
	}

	// Hints find an icon whose filename differs from Icon=; directories and
	// unrelated files are ignored.
	fsys2 := fstest.MapFS{
		"Demo.desktop":             {Data: []byte("[Desktop Entry]\nName=Demo\nIcon=theme-name\n")},
		"usr/share/icons/demo.svg": {Data: []byte("<svg/>")},
		"demo":                     {Data: []byte("binary")},
		"demo.png":                 {Data: []byte(png)},
	}
	de2 := DesktopEntry{Name: "Demo", Icon: "theme-name"}
	data, name, err = readAppImageIcon(fsys2, de2, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if name != "demo.png" || string(data) != png {
		t.Errorf("hint icon = %q %q", name, data)
	}

	if _, _, err := readAppImageIcon(fstest.MapFS{"x.txt": {Data: []byte("x")}}, de); err == nil {
		t.Error("missing icon did not fail")
	}
}

func TestInstallIconData(t *testing.T) {
	iconDir := filepath.Join(t.TempDir(), "icons")
	png := []byte("\x89PNG\r\n\x1a\nraw")
	dest, err := InstallIconData(iconDir, "app", png, "")
	if err != nil {
		t.Fatal(err)
	}
	if dest != filepath.Join(iconDir, "ghpm-app.png") {
		t.Errorf("dest = %q", dest)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != string(png) {
		t.Errorf("icon content = %q, %v", got, err)
	}
	if _, err := InstallIconData(iconDir, "app", []byte("not-an-image"), "txt"); err == nil {
		t.Error("unsupported icon format accepted")
	}
	if _, err := InstallIconData(iconDir, "app", nil, ".png"); err == nil {
		t.Error("empty icon accepted")
	}
}
