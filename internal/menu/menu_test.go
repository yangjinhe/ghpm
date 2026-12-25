package menu

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCreateDesktopEntry(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "applications")
	entry := Entry{
		ID:         "flclash",
		Name:       "FlClash",
		Comment:    "Proxy client",
		Exec:       "/home/a b/bin/FlClash",
		Categories: "Network;",
	}
	path, warnings, err := Create(context.Background(), Options{OS: "linux", Dir: dir}, entry)
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v", warnings)
	}
	if path != filepath.Join(dir, "ghpm-flclash.desktop") {
		t.Errorf("path = %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{
		"[Desktop Entry]",
		"Type=Application",
		"Name=FlClash",
		"Comment=Proxy client",
		`Exec="/home/a b/bin/FlClash"`,
		"Terminal=false",
		"Categories=Network;",
		"StartupNotify=true",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("desktop entry missing %q:\n%s", want, content)
		}
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, err = %v", info.Mode(), err)
	}
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("entry not removed: %v", err)
	}
}

func TestDesktopExecEscapingAndOldPathCleanup(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "ghpm-old.desktop")
	if err := os.WriteFile(old, []byte("[Desktop Entry]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path, warnings, err := Create(context.Background(), Options{OS: "linux", Dir: dir, OldPath: old}, Entry{
		ID: "tool", Name: "Tool", Exec: `/opt/my $app/100%/bin/tool`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v", warnings)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := `Exec="/opt/my \$app/100%%/bin/tool"`; !strings.Contains(string(data), want) {
		t.Errorf("Exec line = %s, want %s", string(data), want)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("old entry still present: %v", err)
	}
	if err := Remove(filepath.Join(dir, "notes.txt")); err == nil {
		t.Error("Remove must refuse non-menu files")
	}
}

func TestDesktopInfo(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "share", "applications")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	entry := "[Desktop Entry]\nType=Application\nName=FlClash\nExec=FlClash %u\n"
	if err := os.WriteFile(filepath.Join(nested, "FlClash.desktop"), []byte(entry), 0o644); err != nil {
		t.Fatal(err)
	}
	name, ok := DesktopInfo(root)
	if !ok || name != "FlClash" {
		t.Errorf("DesktopInfo = %q, %v", name, ok)
	}
	// A file merely ending in .desktop without the section header is ignored.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "junk.desktop"), []byte("Name=Nope\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := DesktopInfo(other); ok {
		t.Error("junk desktop file should not be detected")
	}
}

func TestCreateWindowsShortcut(t *testing.T) {
	dir := t.TempDir()
	var script string
	run := func(ctx context.Context, s string) error {
		script = s
		return os.WriteFile(filepath.Join(dir, "FlClash.lnk"), []byte("shortcut"), 0o644)
	}
	path, warnings, err := Create(context.Background(), Options{
		OS: "windows", Dir: dir, RunScript: run,
	}, Entry{
		ID:      "flclash",
		Name:    "FlClash",
		Comment: "O'Brien client",
		Exec:    `C:\Apps\FlClash\FlClash.exe`,
		WorkDir: `C:\Apps\FlClash`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Errorf("warnings = %v", warnings)
	}
	if path != filepath.Join(dir, "FlClash.lnk") {
		t.Errorf("path = %q", path)
	}
	for _, want := range []string{
		`CreateShortcut('` + filepath.Join(dir, "FlClash.lnk") + `')`,
		`$sc.TargetPath = 'C:\Apps\FlClash\FlClash.exe'`,
		`$sc.WorkingDirectory = 'C:\Apps\FlClash'`,
		`$sc.IconLocation = 'C:\Apps\FlClash\FlClash.exe,0'`,
		`$sc.Description = 'O''Brien client'`,
		`$sc.Save()`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("PowerShell script missing %q:\n%s", want, script)
		}
	}
}

func TestWindowsShortcutDoesNotClobberForeignFile(t *testing.T) {
	dir := t.TempDir()
	foreign := filepath.Join(dir, "FlClash.lnk")
	if err := os.WriteFile(foreign, []byte("someone else"), 0o644); err != nil {
		t.Fatal(err)
	}
	alt := filepath.Join(dir, "FlClash (flclash).lnk")
	run := func(ctx context.Context, s string) error {
		return os.WriteFile(alt, []byte("shortcut"), 0o644)
	}
	path, _, err := Create(context.Background(), Options{OS: "windows", Dir: dir, RunScript: run}, Entry{
		ID: "flclash", Name: "FlClash", Exec: `C:\Apps\FlClash.exe`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != alt {
		t.Errorf("path = %q, want fallback %q", path, alt)
	}
	if data, _ := os.ReadFile(foreign); string(data) != "someone else" {
		t.Errorf("foreign shortcut changed: %q", data)
	}
	// Once the fallback is recorded as this app's entry, upgrades reuse it.
	run2 := func(ctx context.Context, s string) error {
		return os.WriteFile(alt, []byte("shortcut v2"), 0o644)
	}
	path, _, err = Create(context.Background(), Options{OS: "windows", Dir: dir, OldPath: alt, RunScript: run2}, Entry{
		ID: "flclash", Name: "FlClash", Exec: `C:\Apps\FlClash.exe`,
	})
	if err != nil || path != alt {
		t.Fatalf("upgrade path = %q, err = %v", path, err)
	}
}

func TestWindowsShortcutRunnerFailure(t *testing.T) {
	dir := t.TempDir()
	run := func(ctx context.Context, s string) error { return errors.New("policy blocked") }
	_, _, err := Create(context.Background(), Options{OS: "windows", Dir: dir, RunScript: run}, Entry{
		ID: "app", Name: "App", Exec: `C:\app.exe`,
	})
	if err == nil || !strings.Contains(err.Error(), "policy blocked") {
		t.Fatalf("err = %v", err)
	}
}

func makePE(subsystem uint16) []byte {
	const peOff = 0x80
	buf := make([]byte, peOff+94)
	copy(buf, []byte("MZ"))
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], peOff)
	copy(buf[peOff:], []byte("PE\x00\x00"))
	binary.LittleEndian.PutUint16(buf[peOff+20:peOff+22], 0xE0)  // SizeOfOptionalHeader
	binary.LittleEndian.PutUint16(buf[peOff+24:peOff+26], 0x20b) // PE32+
	binary.LittleEndian.PutUint16(buf[peOff+24+68:peOff+24+70], subsystem)
	return buf
}

func TestIsWindowsGUIExecutable(t *testing.T) {
	dir := t.TempDir()
	gui := filepath.Join(dir, "gui.exe")
	if err := os.WriteFile(gui, makePE(2), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsWindowsGUIExecutable(gui) {
		t.Error("GUI subsystem PE not detected")
	}
	cui := filepath.Join(dir, "cli.exe")
	if err := os.WriteFile(cui, makePE(3), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsWindowsGUIExecutable(cui) {
		t.Error("console subsystem PE must not be treated as GUI")
	}
	junk := filepath.Join(dir, "junk.exe")
	if err := os.WriteFile(junk, []byte("not a pe file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if IsWindowsGUIExecutable(junk) {
		t.Error("junk file must not be treated as GUI")
	}
}

func TestFindDesktopEntryMetadata(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "notepadx-1.0")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(sub, "notepadx.desktop")
	content := "[Desktop Entry]\nName=NotepadX\nName[zh_CN]=记事本\nComment=AI-era text workbench\nExec=notepadx %F\nIcon=notepadx\nCategories=Utility;TextEditor;\n"
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	de, ok := FindDesktopEntry(root)
	if !ok {
		t.Fatal("desktop entry not found")
	}
	if de.Path != p || de.Name != "NotepadX" || de.Comment != "AI-era text workbench" ||
		de.Icon != "notepadx" || de.Categories != "Utility;TextEditor;" {
		t.Errorf("DesktopEntry = %+v", de)
	}
}

func TestResolveIcon(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\nfake"

	t.Run("theme name next to desktop", func(t *testing.T) {
		root := t.TempDir()
		appDir := filepath.Join(root, "notepadx-1.0")
		if err := os.MkdirAll(appDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(appDir, "notepadx.desktop"),
			[]byte("[Desktop Entry]\nName=NotepadX\nIcon=notepadx\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		icon := filepath.Join(appDir, "notepadx.png")
		if err := os.WriteFile(icon, []byte(png), 0o644); err != nil {
			t.Fatal(err)
		}
		de, ok := FindDesktopEntry(root)
		if !ok {
			t.Fatal("desktop entry missing")
		}
		if got := ResolveIcon(root, de); got != icon {
			t.Errorf("ResolveIcon = %q, want %q", got, icon)
		}
	})

	t.Run("relative path and hint fallback", func(t *testing.T) {
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "assets"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "app.desktop"),
			[]byte("[Desktop Entry]\nName=My App\nIcon=assets/logo.svg\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		icon := filepath.Join(root, "assets", "logo.svg")
		if err := os.WriteFile(icon, []byte("<svg xmlns=\"http://www.w3.org/2000/svg\"/>"), 0o644); err != nil {
			t.Fatal(err)
		}
		de, _ := FindDesktopEntry(root)
		if got := ResolveIcon(root, de); got != icon {
			t.Errorf("relative icon = %q, want %q", got, icon)
		}

		// A theme name whose bundled filename does not match Icon still
		// resolves through the app-id hint.
		other := t.TempDir()
		if err := os.MkdirAll(filepath.Join(other, "share", "icons"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(other, "other.desktop"),
			[]byte("[Desktop Entry]\nName=Demo\nIcon=missing-theme-name\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		hintIcon := filepath.Join(other, "share", "icons", "demo.png")
		if err := os.WriteFile(hintIcon, []byte(png), 0o644); err != nil {
			t.Fatal(err)
		}
		de, _ = FindDesktopEntry(other)
		if got := ResolveIcon(other, de, "demo"); got != hintIcon {
			t.Errorf("hint icon = %q, want %q", got, hintIcon)
		}
	})

	t.Run("DirIcon content sniff", func(t *testing.T) {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "app.desktop"),
			[]byte("[Desktop Entry]\nName=Demo\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		dirIcon := filepath.Join(root, ".DirIcon")
		if err := os.WriteFile(dirIcon, []byte(png), 0o644); err != nil {
			t.Fatal(err)
		}
		de, _ := FindDesktopEntry(root)
		if got := ResolveIcon(root, de, "demo"); got != dirIcon {
			t.Errorf("ResolveIcon = %q, want %q", got, dirIcon)
		}
	})

	t.Run("outside root rejected", func(t *testing.T) {
		outsideDir := t.TempDir()
		outside := filepath.Join(outsideDir, "secret.png")
		if err := os.WriteFile(outside, []byte(png), 0o644); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, "app.desktop"),
			[]byte("[Desktop Entry]\nName=Demo\nIcon="+outside+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		de, _ := FindDesktopEntry(root)
		if got := ResolveIcon(root, de, "demo"); got != "" {
			t.Errorf("outside absolute icon accepted: %q", got)
		}

		link := filepath.Join(root, "linked.png")
		if err := os.Symlink(outside, link); err == nil {
			if err := os.WriteFile(filepath.Join(root, "app.desktop"),
				[]byte("[Desktop Entry]\nName=Demo\nIcon=linked.png\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			de, _ = FindDesktopEntry(root)
			if got := ResolveIcon(root, de, "demo"); got != "" {
				t.Errorf("symlink outside root accepted: %q", got)
			}
		}
	})
}

func TestInstallIconLifecycle(t *testing.T) {
	const png = "\x89PNG\r\n\x1a\nfake"
	iconDir := filepath.Join(t.TempDir(), "icons")
	srcDir := t.TempDir()

	pngSrc := filepath.Join(srcDir, "a.png")
	if err := os.WriteFile(pngSrc, []byte(png), 0o644); err != nil {
		t.Fatal(err)
	}
	dest, err := InstallIcon(iconDir, "myapp", pngSrc)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(iconDir, "ghpm-myapp.png")
	if dest != want {
		t.Errorf("dest = %q, want %q", dest, want)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != png {
		t.Errorf("icon content = %q, %v", data, err)
	}
	if got := ExistingIcon(iconDir, "myapp"); got != dest {
		t.Errorf("ExistingIcon = %q, want %q", got, dest)
	}

	// A format change on upgrade replaces the stale icon file.
	svgSrc := filepath.Join(srcDir, "a.svg")
	if err := os.WriteFile(svgSrc, []byte("<svg/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	dest2, err := InstallIcon(iconDir, "myapp", svgSrc)
	if err != nil {
		t.Fatal(err)
	}
	if dest2 != filepath.Join(iconDir, "ghpm-myapp.svg") {
		t.Errorf("svg dest = %q", dest2)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Errorf("old png icon still present: %v", err)
	}
	if got := ExistingIcon(iconDir, "myapp"); got != dest2 {
		t.Errorf("ExistingIcon after svg = %q, want %q", got, dest2)
	}

	// Extensionless AppImage-style icons are detected by content.
	dirIconSrc := filepath.Join(srcDir, ".DirIcon")
	if err := os.WriteFile(dirIconSrc, []byte(png), 0o644); err != nil {
		t.Fatal(err)
	}
	sniffed, err := InstallIcon(iconDir, "other", dirIconSrc)
	if err != nil {
		t.Fatal(err)
	}
	if sniffed != filepath.Join(iconDir, "ghpm-other.png") {
		t.Errorf("sniffed dest = %q", sniffed)
	}

	if err := RemoveIcons(iconDir, "myapp"); err != nil {
		t.Fatal(err)
	}
	if got := ExistingIcon(iconDir, "myapp"); got != "" {
		t.Errorf("icon remains after RemoveIcons: %q", got)
	}
	if _, err := os.Stat(dest2); !os.IsNotExist(err) {
		t.Errorf("svg icon still present: %v", err)
	}

	bad := filepath.Join(srcDir, "notes.txt")
	if err := os.WriteFile(bad, []byte("not an image"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallIcon(iconDir, "bad", bad); err == nil {
		t.Error("unsupported icon format accepted")
	}
}

func TestDisplayName(t *testing.T) {
	if got := DisplayName("concord-net/FlClash", "flclash", ""); got != "FlClash" {
		t.Errorf("DisplayName repo = %q", got)
	}
	if got := DisplayName("concord-net/FlClash", "flclash", "Clash Client"); got != "Clash Client" {
		t.Errorf("DisplayName override = %q", got)
	}
	if got := DisplayName("", "tool", ""); got != "tool" {
		t.Errorf("DisplayName id fallback = %q", got)
	}
}
