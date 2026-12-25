package installer

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ghpm/internal/config"
	"ghpm/internal/download"
)

func makeArchive(t *testing.T, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: "tool", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestInstallLayoutAndUpgrade(t *testing.T) {
	versions := map[string][]byte{
		"/1": makeArchive(t, "v1"),
		"/2": makeArchive(t, "v2"),
		"/3": makeArchive(t, "v3"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := versions[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	root := t.TempDir()
	app := config.App{
		ID: "tool", Repo: "acme/tool",
		Match:   config.Match{Platforms: map[string]string{"linux/amd64": "tool_{version}_linux_amd64.tar.gz"}},
		Install: config.Install{Type: "archive", Bin: "tool"},
	}
	fetcher, _ := download.New("")
	req := Request{
		App: app, Tag: "v1.0.0", Version: "1.0.0",
		AssetName: "tool_1.0.0_linux_amd64.tar.gz", AssetURL: srv.URL + "/1",
		DataDir: filepath.Join(root, "data"), BinDir: filepath.Join(root, "bin"),
		CacheDir: filepath.Join(root, "cache"), PruneKeep: 2, Verify: "if-available",
	}
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.BinRel != "tool" {
		t.Errorf("bin rel = %q", res.BinRel)
	}
	versionDir := filepath.Join(root, "data", "apps", "tool", "1.0.0")
	entries, _ := os.ReadDir(versionDir)
	if len(entries) != 1 || entries[0].Name() != "tool" {
		t.Errorf("version dir should only hold the binary, got %v", entries)
	}

	// Upgrade twice; prune_keep=2 should remove 1.0.0.
	req.Tag, req.Version, req.AssetName, req.AssetURL = "v2.0.0", "2.0.0", "tool_2.0.0_linux_amd64.tar.gz", srv.URL+"/2"
	if _, err := Install(context.Background(), fetcher, req); err != nil {
		t.Fatal(err)
	}
	req.Tag, req.Version, req.AssetName, req.AssetURL = "v3.0.0", "3.0.0", "tool_3.0.0_linux_amd64.tar.gz", srv.URL+"/3"
	res, err = Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Removed) != 1 || res.Removed[0] != "1.0.0" {
		t.Errorf("removed = %v", res.Removed)
	}
	if _, err := os.Stat(filepath.Join(versionDir, "..", "1.0.0")); !os.IsNotExist(err) {
		t.Error("old version still present")
	}
	data, err := os.ReadFile(filepath.Join(root, "bin", "tool"))
	if err != nil || string(data) != "v3" {
		t.Errorf("linked content = %q %v", data, err)
	}
	// The downloaded archive stays in the cache, not in the version dir.
	if _, err := os.Stat(filepath.Join(root, "cache", "downloads", "tool", "3.0.0", "tool_3.0.0_linux_amd64.tar.gz")); err != nil {
		t.Errorf("cache asset missing: %v", err)
	}
}

func TestInstallPruneKeepZeroAndDisabled(t *testing.T) {
	versions := map[string][]byte{
		"/1": makeArchive(t, "v1"),
		"/2": makeArchive(t, "v2"),
		"/3": makeArchive(t, "v3"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := versions[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	defer srv.Close()

	root := t.TempDir()
	appDir := filepath.Join(root, "data", "apps", "tool")
	fetcher, _ := download.New("")
	req := Request{
		App: config.App{
			ID: "tool", Repo: "acme/tool",
			Install: config.Install{Type: "archive", Bin: "tool"},
		},
		DataDir: filepath.Join(root, "data"), BinDir: filepath.Join(root, "bin"),
		CacheDir: filepath.Join(root, "cache"), Verify: "skip", PruneKeep: 0,
	}
	install := func(v string) Result {
		t.Helper()
		req.Tag, req.Version = "v"+v, v
		req.AssetName = "tool_" + v + "_linux_amd64.tar.gz"
		req.AssetURL = srv.URL + "/" + v[:1]
		res, err := Install(context.Background(), fetcher, req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	install("1.0.0")
	res := install("2.0.0")
	// prune_keep: 0 keeps only the version being installed.
	if len(res.Removed) != 1 || res.Removed[0] != "1.0.0" {
		t.Errorf("removed = %v, want [1.0.0]", res.Removed)
	}
	if _, err := os.Stat(filepath.Join(appDir, "1.0.0")); !os.IsNotExist(err) {
		t.Errorf("old version still present: %v", err)
	}

	// A negative value opts out of automatic cleanup.
	req.PruneKeep = -1
	res = install("3.0.0")
	if len(res.Removed) != 0 {
		t.Errorf("disabled prune removed %v", res.Removed)
	}
	for _, v := range []string{"2.0.0", "3.0.0"} {
		if _, err := os.Stat(filepath.Join(appDir, v)); err != nil {
			t.Errorf("version %s missing: %v", v, err)
		}
	}
}

func TestInstallAppImageCreatesMenuEntry(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop entries are only written on Linux hosts")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake appimage payload"))
	}))
	defer srv.Close()
	root := t.TempDir()
	menuDir := filepath.Join(root, "applications")
	fetcher, _ := download.New("")
	req := Request{
		App: config.App{
			ID: "flclash", Repo: "concord-net/FlClash",
			Install: config.Install{Type: "appimage"},
		},
		Tag: "v0.9.7", Version: "0.9.7",
		AssetName: "FlClash-0.9.7-linux-amd64.AppImage", AssetURL: srv.URL,
		DataDir: filepath.Join(root, "data"), BinDir: filepath.Join(root, "bin"),
		MenuDir: menuDir, CacheDir: filepath.Join(root, "cache"), PruneKeep: 3,
	}
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(menuDir, "ghpm-flclash.desktop")
	if res.MenuPath != wantPath {
		t.Fatalf("menu path = %q, want %q", res.MenuPath, wantPath)
	}
	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{
		"Name=FlClash",
		`Exec="` + res.LinkPath + `"`,
		"Terminal=false",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("desktop entry missing %q:\n%s", want, content)
		}
	}

	// Upgrade keeps the same menu entry and removes it when menu: never is set.
	req.Tag, req.Version, req.AssetName = "v0.9.8", "0.9.8", "FlClash-0.9.8-linux-amd64.AppImage"
	req.PreviousMenuPath = res.MenuPath
	res, err = Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.MenuPath != wantPath {
		t.Errorf("upgraded menu path = %q, want %q", res.MenuPath, wantPath)
	}
	req.App.Install.Menu = "never"
	req.PreviousMenuPath = res.MenuPath
	res, err = Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.MenuPath != "" {
		t.Errorf("disabled menu path = %q", res.MenuPath)
	}
	if _, err := os.Stat(wantPath); !os.IsNotExist(err) {
		t.Errorf("menu entry still present after menu: never: %v", err)
	}
}

func TestInstallArchiveAutoMenuUsesDesktopName(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop entries are only written on Linux hosts")
	}
	payload := makeZip(t, []zipEntry{
		{name: "FlClash", mode: 0o755, body: "binary"},
		{name: "FlClash.desktop", mode: 0o644, body: "[Desktop Entry]\nType=Application\nName=FlClash Pro\nComment=Proxy client\nExec=FlClash %u\nIcon=FlClash\nCategories=Network;\n"},
		{name: "FlClash.png", mode: 0o644, body: "\x89PNG\r\n\x1a\nicon"},
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	root := t.TempDir()
	menuDir := filepath.Join(root, "applications")
	fetcher, _ := download.New("")
	req := Request{
		App: config.App{
			ID: "flclash", Repo: "concord-net/FlClash",
			Install: config.Install{Type: "archive", Bin: "FlClash"},
		},
		Tag: "v1.0.0", Version: "1.0.0",
		AssetName: "FlClash-1.0.0-linux-amd64.zip", AssetURL: srv.URL,
		DataDir: filepath.Join(root, "data"), BinDir: filepath.Join(root, "bin"),
		MenuDir: menuDir, CacheDir: filepath.Join(root, "cache"), PruneKeep: 3,
	}
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.MenuPath == "" {
		t.Fatal("archive with .desktop file did not get a menu entry")
	}
	data, _ := os.ReadFile(res.MenuPath)
	iconPath := filepath.Join(root, "data", "icons", "ghpm-flclash.png")
	for _, want := range []string{
		"Name=FlClash Pro",
		"Comment=Proxy client",
		"Categories=Network;",
		"Icon=" + iconPath,
		`Exec="` + res.LinkPath + `"`,
	} {
		if !strings.Contains(string(data), want) {
			t.Errorf("desktop entry missing %q:\n%s", want, data)
		}
	}
	if got, err := os.ReadFile(iconPath); err != nil || string(got) != "\x89PNG\r\n\x1a\nicon" {
		t.Errorf("copied icon = %q, %v", got, err)
	}

	// Disabling the menu entry removes both the .desktop file and its icon.
	req.App.Install.Menu = "never"
	req.PreviousMenuPath = res.MenuPath
	res, err = Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.MenuPath != "" {
		t.Errorf("disabled menu path = %q", res.MenuPath)
	}
	if _, err := os.Stat(iconPath); !os.IsNotExist(err) {
		t.Errorf("menu icon still present after menu: never: %v", err)
	}
}

func TestInstallManualMenuForBinary(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux desktop entries are only written on Linux hosts")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("binary"))
	}))
	defer srv.Close()
	root := t.TempDir()
	menuDir := filepath.Join(root, "applications")
	fetcher, _ := download.New("")
	req := Request{
		App: config.App{
			ID: "myapp", Repo: "acme/myapp",
			Install: config.Install{Type: "binary", Menu: "always", MenuName: "My App"},
		},
		Tag: "v1.0.0", Version: "1.0.0",
		AssetName: "myapp-linux-amd64", AssetURL: srv.URL,
		DataDir: filepath.Join(root, "data"), BinDir: filepath.Join(root, "bin"),
		MenuDir: menuDir, CacheDir: filepath.Join(root, "cache"), PruneKeep: 3,
	}
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.MenuPath == "" {
		t.Fatal("install.menu: always did not create an entry")
	}
	data, _ := os.ReadFile(res.MenuPath)
	if !strings.Contains(string(data), "Name=My App") {
		t.Errorf("menu_name not applied:\n%s", data)
	}
	// A plain binary must stay out of the menu in auto mode.
	req.App.Install.Menu = ""
	req.App.ID = "cli"
	req.App.Repo = "acme/cli"
	req.AssetName = "cli-linux-amd64"
	res, err = Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.MenuPath != "" {
		t.Errorf("plain binary should not get a menu entry in auto mode: %q", res.MenuPath)
	}
}

func TestInstallRefusesForeignFile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(makeArchive(t, "v1"))
	}))
	defer srv.Close()
	root := t.TempDir()
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := filepath.Join(binDir, "tool")
	if err := os.WriteFile(foreign, []byte("owned by user"), 0o755); err != nil {
		t.Fatal(err)
	}
	fetcher, _ := download.New("")
	req := Request{
		App: config.App{
			ID: "tool", Repo: "acme/tool",
			Install: config.Install{Type: "archive", Bin: "tool"},
		},
		Tag: "v1.0.0", Version: "1.0.0",
		AssetName: "tool_1.0.0_linux_amd64.tar.gz", AssetURL: srv.URL,
		DataDir: filepath.Join(root, "data"), BinDir: binDir,
		CacheDir: filepath.Join(root, "cache"), PruneKeep: 2,
	}
	if _, err := Install(context.Background(), fetcher, req); !errors.Is(err, ErrExistingBinary) {
		t.Fatalf("want ErrExistingBinary, got %v", err)
	}
	req.Force = true
	if _, err := Install(context.Background(), fetcher, req); err != nil {
		t.Fatalf("force install: %v", err)
	}
}

func TestBinaryInstallUsesAppIDAsLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("#!/bin/sh\necho hi\n"))
	}))
	defer srv.Close()
	root := t.TempDir()
	fetcher, _ := download.New("")
	req := Request{
		App: config.App{ID: "mytool", Repo: "acme/mytool", Install: config.Install{Type: "binary"}},
		Tag: "v1.0.0", Version: "1.0.0",
		AssetName: "mytool-linux-x86_64", AssetURL: srv.URL,
		DataDir: filepath.Join(root, "data"), BinDir: filepath.Join(root, "bin"),
		CacheDir: filepath.Join(root, "cache"), PruneKeep: 2,
	}
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.LinkPath) != "mytool" {
		t.Errorf("link = %q", res.LinkPath)
	}
	if filepath.Base(res.BinRel) != "mytool-linux-x86_64" {
		t.Errorf("binary name changed: %q", res.BinRel)
	}
	data, err := os.ReadFile(filepath.Join(root, "bin", "mytool"))
	if err != nil || len(data) == 0 {
		t.Errorf("link content: %v", err)
	}
}

func TestPkgInstallUsesMacOSInstaller(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("install.type pkg is macOS only")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("fake flat package"))
	}))
	defer srv.Close()
	root := t.TempDir()
	var got []string
	fetcher, _ := download.New("")
	req := Request{
		App:       config.App{ID: "pkgtool", Repo: "acme/pkgtool", Install: config.Install{Type: "pkg"}},
		Tag:       "v1.0.0",
		Version:   "1.0.0",
		AssetName: "pkgtool_1.0.0_darwin_arm64.pkg",
		AssetURL:  srv.URL,
		DataDir:   filepath.Join(root, "data"),
		BinDir:    filepath.Join(root, "bin"),
		CacheDir:  filepath.Join(root, "cache"),
		PruneKeep: 2,
		SudoRunner: func(ctx context.Context, name string, args ...string) error {
			got = append([]string{name}, args...)
			return nil
		},
	}
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Type != "pkg" {
		t.Errorf("type = %q", res.Type)
	}
	idx := -1
	for i, a := range got {
		if a == "installer" {
			idx = i
			break
		}
	}
	if idx < 0 {
		t.Fatalf("installer not invoked: %v", got)
	}
	args := got[idx+1:]
	want := []string{"-pkg", filepath.Join(root, "cache", "packages", req.AssetName), "-target", "/"}
	if len(args) != len(want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Errorf("args = %v, want %v", args, want)
			break
		}
	}
}

func TestPkgInstallRejectedOffMacOS(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("this checks the non-macOS error path")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("package"))
	}))
	defer srv.Close()
	root := t.TempDir()
	fetcher, _ := download.New("")
	req := Request{
		App:       config.App{ID: "pkgtool", Repo: "acme/pkgtool", Install: config.Install{Type: "pkg"}},
		Tag:       "v1.0.0",
		Version:   "1.0.0",
		AssetName: "pkgtool_1.0.0_darwin_arm64.pkg",
		AssetURL:  srv.URL,
		DataDir:   filepath.Join(root, "data"),
		BinDir:    filepath.Join(root, "bin"),
		CacheDir:  filepath.Join(root, "cache"),
		PruneKeep: 2,
	}
	if _, err := Install(context.Background(), fetcher, req); err == nil || !strings.Contains(err.Error(), "macOS") {
		t.Fatalf("want macOS-only error, got %v", err)
	}
}

type zipEntry struct {
	name    string
	mode    os.FileMode
	body    string
	symlink bool
}

func makeZip(t *testing.T, entries []zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		mode := e.mode
		if e.symlink {
			mode = os.ModeSymlink | 0o777
		}
		hdr.SetMode(mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func mottyZip(t *testing.T, body string) []byte {
	t.Helper()
	return makeZip(t, []zipEntry{
		{name: "Motty.app/Contents/Info.plist", mode: 0o644, body: "<plist/>"},
		{name: "Motty.app/Contents/MacOS/motty", mode: 0o644, body: body},
		{name: "Motty.app/Contents/Resources/AppIcon.icns", mode: 0o644, body: "icon"},
		{name: "Motty.app/Contents/Resources/current", mode: 0o777, body: "AppIcon.icns", symlink: true},
	})
}

func newAppServer(t *testing.T, versions map[string][]byte) (*httptest.Server, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := versions[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	return srv, srv.Close
}

func appRequest(root, url, version string) Request {
	return Request{
		App:       config.App{ID: "motty", Repo: "t8y2/motty", Install: config.Install{Type: "app"}},
		Tag:       "v" + version,
		Version:   version,
		AssetName: "motty-" + version + "-darwin-arm64.zip",
		AssetURL:  url,
		DataDir:   filepath.Join(root, "data"),
		BinDir:    filepath.Join(root, "bin"),
		AppsDir:   filepath.Join(root, "Applications"),
		CacheDir:  filepath.Join(root, "cache"),
		PruneKeep: 3,
	}
}

func TestInstallAppBundle(t *testing.T) {
	srv, closeSrv := newAppServer(t, map[string][]byte{
		"/1": mottyZip(t, "app-binary"),
		"/2": mottyZip(t, "app-binary-v2"),
	})
	defer closeSrv()
	root := t.TempDir()
	fetcher, _ := download.New("")

	req := appRequest(root, srv.URL+"/1", "1.0.0")
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Type != "app" {
		t.Errorf("type = %q, want app", res.Type)
	}
	if res.BinRel != "Motty.app" {
		t.Errorf("bin rel = %q", res.BinRel)
	}
	if filepath.Base(res.LinkPath) != "Motty.app" {
		t.Errorf("link = %q", res.LinkPath)
	}
	target, err := os.Readlink(res.LinkPath)
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	if target != res.BinPath {
		t.Errorf("link target = %q, want %q", target, res.BinPath)
	}
	exe := filepath.Join(res.BinPath, "Contents", "MacOS", "motty")
	if info, err := os.Stat(exe); err != nil || info.Mode().Perm()&0o111 == 0 {
		t.Errorf("bundle executable mode not restored: %v %v", info, err)
	}
	link := filepath.Join(res.BinPath, "Contents", "Resources", "current")
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("bundle symlink was not preserved: %v %v", info, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "bin", "Motty.app")); !os.IsNotExist(err) {
		t.Errorf("app must not be linked into bin dir: %v", err)
	}

	// Upgrading repoints the same /Applications-style link.
	req = appRequest(root, srv.URL+"/2", "2.0.0")
	res2, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	target, err = os.Readlink(res2.LinkPath)
	if err != nil {
		t.Fatal(err)
	}
	if target != res2.BinPath || !strings.Contains(target, string(filepath.Separator)+"2.0.0"+string(filepath.Separator)) {
		t.Errorf("upgraded link = %q, want version 2 %q", target, res2.BinPath)
	}
}

func TestInstallAppBundleAutoDetect(t *testing.T) {
	srv, closeSrv := newAppServer(t, map[string][]byte{"/1": mottyZip(t, "app")})
	defer closeSrv()
	root := t.TempDir()
	fetcher, _ := download.New("")
	req := appRequest(root, srv.URL+"/1", "1.0.0")
	req.App.Install.Type = "" // inferred as archive from the .zip name
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Type != "app" || res.BinRel != "Motty.app" {
		t.Errorf("auto detect = %+v", res)
	}
	if _, err := os.Readlink(res.LinkPath); err != nil {
		t.Errorf("app link missing: %v", err)
	}
}

func TestArchiveWithCLIAndAppKeepsCLI(t *testing.T) {
	payload := makeZip(t, []zipEntry{
		{name: "tool", mode: 0o755, body: "cli"},
		{name: "Tool.app/Contents/Info.plist", mode: 0o644, body: "<plist/>"},
		{name: "Tool.app/Contents/MacOS/tool", mode: 0o755, body: "gui"},
	})
	srv, closeSrv := newAppServer(t, map[string][]byte{"/1": payload})
	defer closeSrv()
	root := t.TempDir()
	fetcher, _ := download.New("")
	req := appRequest(root, srv.URL+"/1", "1.0.0")
	req.App.Install.Type = ""
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Type != "archive" || res.BinRel != "tool" {
		t.Errorf("CLI should win when both exist: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "bin", "tool")); err != nil {
		t.Errorf("CLI link missing: %v", err)
	}
}

func TestAppTypeRequiresBundle(t *testing.T) {
	payload := makeZip(t, []zipEntry{{name: "tool", mode: 0o755, body: "cli"}})
	srv, closeSrv := newAppServer(t, map[string][]byte{"/1": payload})
	defer closeSrv()
	root := t.TempDir()
	fetcher, _ := download.New("")
	_, err := Install(context.Background(), fetcher, appRequest(root, srv.URL+"/1", "1.0.0"))
	if err == nil || !strings.Contains(err.Error(), ".app") {
		t.Fatalf("want missing bundle error, got %v", err)
	}
}

func TestDMGRequiresMacOS(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("the macOS path is covered by the darwin test")
	}
	root := t.TempDir()
	req := Request{
		App:       config.App{ID: "motty", Repo: "t8y2/motty", Install: config.Install{Type: "dmg"}},
		Tag:       "v1.0.0",
		Version:   "1.0.0",
		AssetName: "motty-1.0.0-darwin-arm64.dmg",
		AssetURL:  "http://127.0.0.1:1/motty.dmg",
		DataDir:   filepath.Join(root, "data"),
		BinDir:    filepath.Join(root, "bin"),
		AppsDir:   filepath.Join(root, "Applications"),
		CacheDir:  filepath.Join(root, "cache"),
	}
	// The guard fires before any download, so a nil fetcher is safe here.
	if _, err := Install(context.Background(), nil, req); err == nil || !strings.Contains(err.Error(), "macOS") {
		t.Fatalf("want macOS-only error, got %v", err)
	}
}

func TestArchiveTypeRoutesDMGAssetToMacOSPath(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("the macOS path mounts the image for real")
	}
	root := t.TempDir()
	req := appRequest(root, "http://127.0.0.1:1/motty.dmg", "1.0.0")
	req.App.Install.Type = "archive" // stale config from ghpm add
	req.AssetName = "HGhub_0.0.2_arm64.dmg"
	if _, err := Install(context.Background(), nil, req); err == nil || !strings.Contains(err.Error(), "macOS") {
		t.Fatalf("dmg asset with archive type should route to the dmg path, got %v", err)
	}
}

func TestInstallLinkCollisionFallsBackToAppID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(makeArchive(t, "v1"))
	}))
	defer srv.Close()
	root := t.TempDir()
	fetcher, _ := download.New("")
	req := Request{
		App:       config.App{ID: "testghpm", Repo: "acme/tool", Install: config.Install{Type: "archive"}},
		Tag:       "v1.0.0",
		Version:   "1.0.0",
		AssetName: "tool_1.0.0_linux_amd64.tar.gz",
		AssetURL:  srv.URL,
		DataDir:   filepath.Join(root, "data"),
		BinDir:    filepath.Join(root, "bin"),
		CacheDir:  filepath.Join(root, "cache"),
		PruneKeep: 2,
		ReservedLinks: map[string]string{
			filepath.Join(root, "bin", "tool"): "tool",
		},
	}
	res, err := Install(context.Background(), fetcher, req)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(res.LinkPath) != "testghpm" {
		t.Errorf("link = %q, want the app id", res.LinkPath)
	}
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "used by app") {
		t.Errorf("warnings = %v", res.Warnings)
	}
	if _, err := os.Lstat(filepath.Join(root, "bin", "tool")); !os.IsNotExist(err) {
		t.Errorf("the other app's link was touched: %v", err)
	}
	if target, err := os.Readlink(res.LinkPath); err != nil || target != res.BinPath {
		t.Errorf("fallback link = %q, %v; want %q", target, err, res.BinPath)
	}
}

func TestInstallExplicitLinkCollisionFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(makeArchive(t, "v1"))
	}))
	defer srv.Close()
	root := t.TempDir()
	fetcher, _ := download.New("")
	req := Request{
		App: config.App{ID: "testghpm", Repo: "acme/tool",
			Install: config.Install{Type: "archive", Link: "tool"}},
		Tag:       "v1.0.0",
		Version:   "1.0.0",
		AssetName: "tool_1.0.0_linux_amd64.tar.gz",
		AssetURL:  srv.URL,
		DataDir:   filepath.Join(root, "data"),
		BinDir:    filepath.Join(root, "bin"),
		CacheDir:  filepath.Join(root, "cache"),
		PruneKeep: 2,
		ReservedLinks: map[string]string{
			filepath.Join(root, "bin", "tool"): "tool",
		},
	}
	if _, err := Install(context.Background(), fetcher, req); err == nil || !strings.Contains(err.Error(), "already used by app") {
		t.Fatalf("want link collision error, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "bin", "tool")); !os.IsNotExist(err) {
		t.Errorf("a link was created despite the collision: %v", err)
	}
}
