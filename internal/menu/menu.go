// Package menu creates and removes per-user application menu entries:
// freedesktop .desktop files on Linux and Start Menu shortcuts on Windows.
package menu

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
)

// Entry is the launcher information shared by both menu formats.
type Entry struct {
	ID         string
	Name       string
	Comment    string
	Exec       string // executable the launcher should start
	WorkDir    string // working directory (used by Windows shortcuts)
	Icon       string // optional icon path
	Categories string // freedesktop categories, default Utility;
}

// Options configures where and how a menu entry is written. OS defaults to
// runtime.GOOS. OldPath is the entry recorded for this app before an upgrade,
// so it can be replaced or cleaned up when the file name changes.
type Options struct {
	OS        string
	Dir       string
	OldPath   string
	RunScript func(ctx context.Context, script string) error // test hook for PowerShell
}

// Create writes or updates the application menu entry and returns its path.
// Failures to delete a superseded OldPath are returned as advisory warnings;
// failing to write the new entry is an error.
func Create(ctx context.Context, opts Options, e Entry) (string, []string, error) {
	osName := strings.ToLower(strings.TrimSpace(opts.OS))
	if osName == "" {
		osName = runtime.GOOS
	}
	if strings.TrimSpace(opts.Dir) == "" {
		return "", nil, errors.New("menu directory is empty")
	}
	if strings.TrimSpace(e.Exec) == "" {
		return "", nil, errors.New("menu entry has no executable")
	}
	if strings.TrimSpace(e.ID) == "" && strings.TrimSpace(e.Name) == "" {
		return "", nil, errors.New("menu entry needs an id or name")
	}

	var (
		path string
		err  error
	)
	switch osName {
	case "linux":
		path, err = createDesktop(opts.Dir, e)
	case "windows":
		path, err = createShortcut(ctx, opts, e)
	default:
		return "", nil, fmt.Errorf("menu entries are not supported on %s", osName)
	}
	if err != nil {
		return "", nil, err
	}

	var warnings []string
	if opts.OldPath != "" && !samePath(opts.OldPath, path) {
		if rmErr := Remove(opts.OldPath); rmErr != nil {
			warnings = append(warnings, fmt.Sprintf("could not remove old menu entry %s: %v", opts.OldPath, rmErr))
		}
	}
	return path, warnings, nil
}

// Remove deletes a ghpm-generated menu entry. It refuses paths that do not
// look like .desktop or .lnk files so a corrupted state record cannot delete
// arbitrary files.
func Remove(path string) error {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".desktop", ".lnk":
	default:
		return fmt.Errorf("refusing to remove %s: not a menu entry", path)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// DisplayName picks the label shown in menus: explicit config first, then the
// repository name (which preserves the project's capitalization), then id.
func DisplayName(repo, id, override string) string {
	if s := oneLine(override); s != "" {
		return s
	}
	repo = strings.TrimSpace(repo)
	if i := strings.LastIndex(repo, "/"); i >= 0 && i+1 < len(repo) {
		if s := oneLine(repo[i+1:]); s != "" {
			return s
		}
	}
	return oneLine(id)
}

// createDesktop writes a freedesktop desktop entry. The file name is derived
// from the app id so upgrades always overwrite the same entry.
func createDesktop(dir string, e Entry) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	id := sanitizeFileToken(e.ID)
	if id == "" {
		id = sanitizeFileToken(e.Name)
	}
	if id == "" {
		id = "app"
	}
	name := oneLine(e.Name)
	if name == "" {
		name = oneLine(e.ID)
	}
	categories := oneLine(e.Categories)
	if categories == "" {
		categories = "Utility;"
	}
	var b strings.Builder
	b.WriteString("[Desktop Entry]\n")
	b.WriteString("Type=Application\n")
	b.WriteString("Version=1.0\n")
	fmt.Fprintf(&b, "Name=%s\n", escapeDesktopValue(name))
	if comment := oneLine(e.Comment); comment != "" {
		fmt.Fprintf(&b, "Comment=%s\n", escapeDesktopValue(comment))
	}
	fmt.Fprintf(&b, "Exec=%s\n", quoteExec(e.Exec))
	if icon := oneLine(e.Icon); icon != "" {
		fmt.Fprintf(&b, "Icon=%s\n", escapeDesktopValue(icon))
	}
	b.WriteString("Terminal=false\n")
	fmt.Fprintf(&b, "Categories=%s\n", categories)
	b.WriteString("StartupNotify=true\n")

	path := filepath.Join(dir, "ghpm-"+id+".desktop")
	if err := writeFileAtomic(path, []byte(b.String()), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// createShortcut asks Windows Script Host (through PowerShell) to create a
// .lnk in the Start Menu. TargetPath points at the versioned executable, so
// callers update the shortcut on upgrade and rollback.
func createShortcut(ctx context.Context, opts Options, e Entry) (string, error) {
	dir := opts.Dir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := sanitizeWindowsName(e.Name)
	if name == "" {
		name = sanitizeWindowsName(e.ID)
	}
	if name == "" {
		name = "app"
	}
	path := filepath.Join(dir, name+".lnk")
	// Never quietly clobber a shortcut that did not belong to this app.
	if _, err := os.Stat(path); err == nil && !samePath(opts.OldPath, path) {
		alt := name + " (" + sanitizeWindowsName(e.ID) + ")"
		path = filepath.Join(dir, alt+".lnk")
	}
	script := buildPowerShell(path, e)
	run := opts.RunScript
	if run == nil {
		run = runPowerShell
	}
	if err := run(ctx, script); err != nil {
		return "", err
	}
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		return "", fmt.Errorf("shortcut %s was not created", path)
	}
	return path, nil
}

// buildPowerShell builds the WScript.Shell script used to create a .lnk.
// Every value is single-quoted with PowerShell escaping and stripped of line
// breaks so untrusted metadata cannot inject extra commands.
func buildPowerShell(lnk string, e Entry) string {
	target := oneLine(e.Exec)
	workDir := oneLine(e.WorkDir)
	if workDir == "" {
		workDir = filepath.Dir(target)
	}
	icon := oneLine(e.Icon)
	if icon == "" {
		icon = target
	}
	iconLoc := icon + ",0"
	desc := oneLine(e.Comment)
	if desc == "" {
		desc = oneLine(e.Name)
	}
	var b strings.Builder
	b.WriteString("$ErrorActionPreference = 'Stop'\n")
	b.WriteString("$ws = New-Object -ComObject WScript.Shell\n")
	fmt.Fprintf(&b, "$sc = $ws.CreateShortcut(%s)\n", psQuote(lnk))
	fmt.Fprintf(&b, "$sc.TargetPath = %s\n", psQuote(target))
	fmt.Fprintf(&b, "$sc.WorkingDirectory = %s\n", psQuote(workDir))
	fmt.Fprintf(&b, "$sc.IconLocation = %s\n", psQuote(iconLoc))
	fmt.Fprintf(&b, "$sc.Description = %s\n", psQuote(desc))
	b.WriteString("$sc.Save()\n")
	return b.String()
}

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(oneLine(s), "'", "''") + "'"
}

// runPowerShell creates shortcuts with the built-in Windows PowerShell; pwsh
// is tried as a fallback when powershell.exe is unavailable.
func runPowerShell(ctx context.Context, script string) error {
	var lastErr error
	for _, exe := range []string{"powershell.exe", "pwsh"} {
		cmd := exec.CommandContext(ctx, exe, "-NoProfile", "-NonInteractive",
			"-ExecutionPolicy", "Bypass", "-Command", script)
		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}
		if errors.Is(err, exec.ErrNotFound) {
			lastErr = err
			continue
		}
		return fmt.Errorf("%s failed: %v: %s", exe, err, snippet(out))
	}
	return fmt.Errorf("cannot run PowerShell: %w", lastErr)
}

// DesktopEntry is the subset of a freedesktop .desktop file ghpm reuses when
// generating its own launcher from an archive.
type DesktopEntry struct {
	Path       string // location inside the extracted tree
	Name       string
	Comment    string
	Icon       string
	Categories string
}

// FindDesktopEntry scans an extracted tree for a freedesktop .desktop file and
// returns its launcher metadata. ok reports whether a valid desktop entry
// exists, which is also used to auto-enable menu entries for GUI archives.
func FindDesktopEntry(dir string) (de DesktopEntry, ok bool) {
	bestDepth := -1
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".desktop") {
			return nil
		}
		rel, relErr := filepath.Rel(dir, p)
		if relErr != nil {
			return nil
		}
		depth := strings.Count(rel, string(filepath.Separator))
		if bestDepth >= 0 && depth >= bestDepth {
			return nil
		}
		data, readErr := readSmallFile(p, 256<<10)
		if readErr != nil {
			return nil
		}
		if !hasDesktopHeader(string(data)) {
			return nil
		}
		bestDepth = depth
		de = parseDesktopEntry(string(data), p)
		ok = true
		return nil
	})
	return de, ok
}

// DesktopInfo returns just the display name for callers that do not need the
// icon and comment metadata.
func DesktopInfo(dir string) (name string, ok bool) {
	de, ok := FindDesktopEntry(dir)
	return de.Name, ok
}

// parseDesktopEntry reads the unlocalized keys of the [Desktop Entry] group.
// Localized Name[xx]= variants are ignored because ghpm writes one label.
func parseDesktopEntry(content, path string) DesktopEntry {
	de := DesktopEntry{Path: path}
	inEntry := false
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "[Desktop Entry]" {
			inEntry = true
			continue
		}
		if strings.HasPrefix(line, "[") {
			if inEntry {
				break
			}
			continue
		}
		if !inEntry {
			continue
		}
		key, val, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		if strings.Contains(key, "[") {
			continue
		}
		val = strings.TrimSpace(val)
		switch key {
		case "Name":
			if de.Name == "" {
				de.Name = oneLine(val)
			}
		case "Comment":
			if de.Comment == "" {
				de.Comment = oneLine(val)
			}
		case "Icon":
			if de.Icon == "" {
				de.Icon = oneLine(val)
			}
		case "Categories":
			if de.Categories == "" {
				de.Categories = oneLine(val)
			}
		}
	}
	return de
}

func readSmallFile(path string, limit int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func hasDesktopHeader(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		if strings.TrimSpace(strings.TrimSuffix(line, "\r")) == "[Desktop Entry]" {
			return true
		}
	}
	return false
}

const maxIconBytes = 4 << 20

// IconDir returns the per-user directory where ghpm stores launcher icons.
// Keeping them outside version directories makes icons survive upgrades,
// rollbacks and pruning.
func IconDir(dataDir string) string { return filepath.Join(dataDir, "icons") }

// ResolveIcon locates the icon referenced by a bundled desktop entry inside
// root. When Icon= is a theme name whose file ships next to the desktop entry
// (e.g. notepadx.desktop with Icon=notepadx and notepadx.png), the matching
// image is found by stem. hints are extra stems such as app id and binary
// name. Paths outside root are never returned.
func ResolveIcon(root string, de DesktopEntry, hints ...string) string {
	if strings.TrimSpace(root) == "" {
		return ""
	}
	root = filepath.Clean(root)
	desktopDir := ""
	if de.Path != "" {
		desktopDir = filepath.Dir(de.Path)
	}
	icon := strings.TrimSpace(de.Icon)
	// Absolute and relative path references are only trusted when they stay
	// inside the extracted tree; never copy an arbitrary host file.
	if icon != "" && (filepath.IsAbs(icon) || strings.ContainsAny(icon, "/\\")) {
		var candidates []string
		if filepath.IsAbs(icon) {
			candidates = []string{icon}
		} else {
			candidates = []string{filepath.Join(desktopDir, icon), filepath.Join(root, icon)}
		}
		for _, p := range candidates {
			if validIconFile(root, p) {
				return filepath.Clean(p)
			}
		}
	}
	explicit := ""
	if icon != "" && !strings.ContainsAny(icon, "/\\") {
		explicit = icon
	}
	allHints := append([]string{de.Name}, hints...)

	type iconMatch struct {
		path    string
		rank    int
		extRank int
		depth   int
		order   int
		sameDir bool
	}
	better := func(a, b iconMatch) bool {
		if a.rank != b.rank {
			return a.rank < b.rank
		}
		if a.sameDir != b.sameDir {
			return a.sameDir
		}
		if a.extRank != b.extRank {
			return a.extRank < b.extRank
		}
		if a.depth != b.depth {
			return a.depth < b.depth
		}
		return a.order < b.order
	}
	best := iconMatch{}
	found := false
	order := 0
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		order++
		base := filepath.Base(p)
		resolved := p
		if d.Type()&os.ModeSymlink != 0 {
			rp, resolveErr := filepath.EvalSymlinks(p)
			if resolveErr != nil {
				return nil
			}
			resolved = rp
		}
		if !validIconFile(root, resolved) {
			return nil
		}
		isDirIcon := strings.EqualFold(base, ".DirIcon")
		ext := iconFileExt(resolved)
		if ext == "" {
			if !isDirIcon {
				return nil
			}
			// Extracted app directories ship .DirIcon without an extension.
			ext = sniffIconFileExt(resolved)
			if ext == "" {
				return nil
			}
		}
		rank := -1
		switch {
		case explicit != "" && (strings.EqualFold(base, explicit) || normIconStem(base) == normIconStem(explicit)):
			rank = 0
		default:
			for _, h := range allHints {
				if norm := normIconStem(h); norm != "" && normIconStem(base) == norm {
					rank = 1
					break
				}
			}
			if rank < 0 && isDirIcon {
				rank = 2
			}
		}
		if rank < 0 {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		m := iconMatch{
			path:    resolved,
			rank:    rank,
			extRank: iconExtRank(ext),
			depth:   strings.Count(rel, string(filepath.Separator)),
			order:   order,
			sameDir: desktopDir != "" && filepath.Dir(p) == desktopDir,
		}
		if !found || better(m, best) {
			best = m
			found = true
		}
		return nil
	})
	if !found {
		return ""
	}
	return best.path
}

// validIconFile accepts small regular images that resolve inside root.
func validIconFile(root, p string) bool {
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxIconBytes {
		return false
	}
	return pathWithin(root, p)
}

func pathWithin(root, p string) bool {
	rootReal, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	pReal, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(rootReal, pReal)
	if err != nil || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// InstallIcon copies source into iconDir as ghpm-<id><ext> so the launcher
// icon has a stable absolute path that survives version pruning. An older
// icon in another format for the same app is removed.
func InstallIcon(iconDir, appID, source string) (string, error) {
	if strings.TrimSpace(source) == "" {
		return "", errors.New("empty icon source")
	}
	info, err := os.Stat(source)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", filepath.Base(source))
	}
	if info.Size() <= 0 || info.Size() > maxIconBytes {
		return "", fmt.Errorf("%s is too large for an icon", filepath.Base(source))
	}
	f, err := os.Open(source)
	if err != nil {
		return "", err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxIconBytes+1))
	_ = f.Close()
	if err != nil {
		return "", err
	}
	if len(data) > maxIconBytes {
		return "", fmt.Errorf("%s is too large for an icon", filepath.Base(source))
	}
	return installIconData(iconDir, appID, data, iconFileExt(source))
}

// InstallIconData writes raw icon bytes (for example an icon extracted from
// an AppImage) to the app's stable icon path.
func InstallIconData(iconDir, appID string, data []byte, ext string) (string, error) {
	if len(data) == 0 || len(data) > maxIconBytes {
		return "", errors.New("icon data is empty or too large")
	}
	return installIconData(iconDir, appID, data, normalizeIconExt(ext))
}

func installIconData(iconDir, appID string, data []byte, ext string) (string, error) {
	if len(data) == 0 || len(data) > maxIconBytes {
		return "", errors.New("icon data is empty or too large")
	}
	ext = normalizeIconExt(ext)
	if ext == "" {
		ext = sniffIconExt(data)
	}
	if ext == "" {
		return "", errors.New("unsupported icon format")
	}
	absDir, err := filepath.Abs(iconDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return "", err
	}
	id := sanitizeFileToken(appID)
	if id == "" {
		id = "app"
	}
	dest := filepath.Join(absDir, "ghpm-"+id+ext)
	if err := writeFileAtomic(dest, data, 0o644); err != nil {
		return "", err
	}
	removeOtherIcons(absDir, "ghpm-"+id, dest)
	return dest, nil
}

// normalizeIconExt accepts "png" or ".png" and rejects unsupported formats.
func normalizeIconExt(ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	if ext == "" {
		return ""
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}
	if iconExtRank(ext) >= 99 {
		return ""
	}
	return ext
}

// ExistingIcon returns the icon previously installed for an app, if any.
func ExistingIcon(iconDir, appID string) string {
	absDir, err := filepath.Abs(iconDir)
	if err != nil {
		return ""
	}
	id := sanitizeFileToken(appID)
	if id == "" {
		id = "app"
	}
	prefix := "ghpm-" + id
	entries, err := os.ReadDir(absDir)
	if err != nil {
		return ""
	}
	best := ""
	bestRank := 99
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		rank := iconExtRank(strings.TrimPrefix(e.Name(), prefix))
		if rank >= 99 {
			continue
		}
		p := filepath.Join(absDir, e.Name())
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if best == "" || rank < bestRank {
			best, bestRank = p, rank
		}
	}
	return best
}

// RemoveIcons deletes every ghpm-installed icon for an app.
func RemoveIcons(iconDir, appID string) error {
	absDir, err := filepath.Abs(iconDir)
	if err != nil {
		return err
	}
	id := sanitizeFileToken(appID)
	if id == "" {
		id = "app"
	}
	prefix := "ghpm-" + id
	entries, err := os.ReadDir(absDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var firstErr error
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		if iconExtRank(strings.TrimPrefix(e.Name(), prefix)) >= 99 {
			continue
		}
		if rmErr := os.Remove(filepath.Join(absDir, e.Name())); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) && firstErr == nil {
			firstErr = rmErr
		}
	}
	return firstErr
}

// removeOtherIcons is best-effort cleanup of a stale format after a successful
// icon copy; the new icon is already written, so failures are not fatal.
func removeOtherIcons(dir, prefix, keep string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), prefix) {
			continue
		}
		if iconExtRank(strings.TrimPrefix(e.Name(), prefix)) >= 99 {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if p != keep {
			_ = os.Remove(p)
		}
	}
}

func iconFileExt(name string) string {
	ext := strings.ToLower(filepath.Ext(name))
	if iconExtRank(ext) < 99 {
		return ext
	}
	return ""
}

// iconExtRank orders preferred formats; values >= 99 are unsupported.
func iconExtRank(ext string) int {
	switch strings.ToLower(ext) {
	case ".png":
		return 0
	case ".svg":
		return 1
	case ".svgz":
		return 2
	case ".ico":
		return 3
	case ".xpm":
		return 4
	}
	return 99
}

func sniffIconFileExt(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 1024)
	n, _ := io.ReadFull(f, buf)
	return sniffIconExt(buf[:n])
}

func sniffIconExt(data []byte) string {
	if bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return ".png"
	}
	if len(data) >= 4 && data[0] == 0 && data[1] == 0 && data[2] == 1 && data[3] == 0 {
		return ".ico"
	}
	text := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(string(data), "\xef\xbb\xbf")))
	if strings.HasPrefix(text, "<svg") || (strings.HasPrefix(text, "<?xml") && strings.Contains(text, "<svg")) {
		return ".svg"
	}
	if strings.HasPrefix(text, "/* xpm */") {
		return ".xpm"
	}
	return ""
}

// normIconStem reduces an icon reference or filename to lowercase letters and
// digits so NotepadX, notepadx.png and notepad-x.svg compare equal.
func normIconStem(s string) string {
	s = filepath.Base(oneLine(s))
	if ext := filepath.Ext(s); ext != "" && iconExtRank(strings.ToLower(ext)) < 99 {
		s = strings.TrimSuffix(s, ext)
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// IsWindowsGUIExecutable reports whether path is a PE executable built for
// the Windows GUI subsystem (as opposed to a console program). It lets
// ghpm create Start Menu shortcuts for GUI tools like FlClash without adding
// entries for command-line utilities.
func IsWindowsGUIExecutable(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var dos [64]byte
	if _, err := io.ReadFull(f, dos[:]); err != nil {
		return false
	}
	if dos[0] != 'M' || dos[1] != 'Z' {
		return false
	}
	peOff := int64(binary.LittleEndian.Uint32(dos[0x3c:0x40]))
	if peOff <= 0 || peOff > 1<<20 {
		return false
	}
	// PE signature (4) + COFF header (20) + the first 70 bytes of the
	// optional header, enough to cover Magic and Subsystem.
	var hdr [94]byte
	if _, err := f.ReadAt(hdr[:], peOff); err != nil {
		return false
	}
	if string(hdr[:4]) != "PE\x00\x00" {
		return false
	}
	sizeOfOptional := binary.LittleEndian.Uint16(hdr[20:22])
	if sizeOfOptional < 70 {
		return false
	}
	magic := binary.LittleEndian.Uint16(hdr[24:26])
	if magic != 0x10b && magic != 0x20b {
		return false
	}
	subsystem := binary.LittleEndian.Uint16(hdr[24+68 : 24+70])
	return subsystem == 2 // IMAGE_SUBSYSTEM_WINDOWS_GUI
}

func quoteExec(path string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range path {
		switch r {
		case '\\', '"', '`', '$':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func oneLine(s string) string {
	s = strings.TrimSpace(s)
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	return strings.TrimSpace(strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return r == '\r' || r == '\n'
	}), " "))
}

// escapeDesktopValue keeps desktop entry strings single-line; leading and
// trailing spaces are not allowed by the spec.
func escapeDesktopValue(s string) string {
	s = oneLine(s)
	var b strings.Builder
	for i, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case ' ':
			// The spec requires escaping spaces at the start/end of a value.
			if i == 0 || i == len(s)-1 {
				b.WriteString(`\s`)
			} else {
				b.WriteByte(' ')
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sanitizeFileToken(s string) string {
	var b strings.Builder
	for _, r := range oneLine(s) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "._-")
}

// sanitizeWindowsName produces a safe Windows file name while preserving the
// user-facing label.
func sanitizeWindowsName(s string) string {
	var b strings.Builder
	for _, r := range oneLine(s) {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	out := strings.TrimRight(strings.TrimSpace(b.String()), ". ")
	if rs := []rune(out); len(rs) > 100 {
		out = string(rs[:100])
	}
	return out
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".ghpm-menu-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func samePath(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ca, cb := filepath.Clean(a), filepath.Clean(b)
	return ca == cb
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300] + "..."
	}
	return s
}
