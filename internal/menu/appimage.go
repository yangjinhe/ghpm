package menu

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/CalebQ42/squashfs"
)

const (
	appImageMagic   = "hsqs"
	maxAppImageScan = 16 << 20
)

// AppImageInfo is the launcher metadata read from the squashfs payload of an
// AppImage without executing it.
type AppImageInfo struct {
	Desktop DesktopEntry
	Icon    []byte
	IconExt string
}

// ReadAppImage reads the .desktop entry and icon embedded in an AppImage. An
// AppImage is an ELF runtime followed by a squashfs filesystem, so the payload
// has no fixed offset; scanning for valid squashfs headers skips the runtime
// safely. It is best-effort: unreadable or unusual AppImages simply return ok
// false and callers keep a launcher without an icon.
func ReadAppImage(appImage string, hints ...string) (AppImageInfo, bool) {
	f, err := os.Open(appImage)
	if err != nil {
		return AppImageInfo{}, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() <= 0 {
		return AppImageInfo{}, false
	}
	rdr, ok := findAppImageSquashfs(f, st.Size())
	if !ok {
		return AppImageInfo{}, false
	}
	fsys := fs.FS(rdr.FS)
	desktopName := findAppImageDesktop(fsys)
	if desktopName == "" {
		return AppImageInfo{}, false
	}
	content, _, err := readSquashfsFile(fsys, desktopName, 256<<10)
	if err != nil || !hasDesktopHeader(string(content)) {
		return AppImageInfo{}, false
	}
	info := AppImageInfo{Desktop: parseDesktopEntry(string(content), desktopName)}
	if data, name, err := readAppImageIcon(fsys, info.Desktop, hints...); err == nil && len(data) > 0 {
		ext := iconFileExt(name)
		if ext == "" {
			ext = sniffIconExt(data)
		}
		if ext != "" {
			info.Icon = data
			info.IconExt = ext
		}
	}
	return info, true
}

// findAppImageSquashfs scans the leading runtime bytes for a squashfs
// superblock. The runtime is tiny compared to the payload, so the scan is
// capped to avoid reading a large AppImage end-to-end when it is not one.
func findAppImageSquashfs(f *os.File, size int64) (squashfs.Reader, bool) {
	limit := size
	if limit > maxAppImageScan {
		limit = maxAppImageScan
	}
	const chunk = 1 << 20
	buf := make([]byte, chunk+len(appImageMagic)-1)
	tried := 0
	for start := int64(0); start < limit && tried < 64; start += chunk {
		want := int64(len(buf))
		if start+want > size {
			want = size - start
		}
		if want < int64(len(appImageMagic)) {
			break
		}
		n, err := f.ReadAt(buf[:want], start)
		if n < len(appImageMagic) {
			if err != nil {
				break
			}
			continue
		}
		data := buf[:n]
		process := n
		if process > chunk {
			process = chunk
		}
		for i := 0; i+len(appImageMagic) <= n && i < process; i++ {
			if string(data[i:i+len(appImageMagic)]) != appImageMagic {
				continue
			}
			pos := start + int64(i)
			if pos >= limit {
				break
			}
			tried++
			if rdr, rerr := squashfs.NewReaderAtOffset(f, pos); rerr == nil {
				return rdr, true
			}
			if tried >= 64 {
				break
			}
		}
	}
	return squashfs.Reader{}, false
}

// findAppImageDesktop looks for the entry file AppImages place at the image
// root, falling back to the standard applications directory.
func findAppImageDesktop(fsys fs.FS) string {
	for _, dir := range []string{".", "usr/share/applications"} {
		entries, err := fs.ReadDir(fsys, dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.EqualFold(path.Ext(e.Name()), ".desktop") {
				continue
			}
			if dir == "." {
				return e.Name()
			}
			return dir + "/" + e.Name()
		}
	}
	return ""
}

// readSquashfsFile reads a bounded file from the squashfs image, following
// symlinks that stay inside the image.
func readSquashfsFile(fsys fs.FS, name string, limit int64) ([]byte, string, error) {
	current := path.Clean(name)
	for i := 0; i < 4; i++ {
		if current == "." || current == ".." || strings.HasPrefix(current, "../") || strings.HasPrefix(current, "/") {
			return nil, "", errors.New("invalid path in AppImage")
		}
		f, err := fsys.Open(current)
		if err != nil {
			return nil, "", err
		}
		if sl, ok := f.(interface {
			IsSymlink() bool
			SymlinkPath() string
		}); ok && sl.IsSymlink() {
			target := sl.SymlinkPath()
			_ = f.Close()
			if strings.HasPrefix(target, "/") {
				target = strings.TrimPrefix(target, "/")
			} else {
				target = path.Join(path.Dir(current), target)
			}
			current = path.Clean(target)
			continue
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close()
			return nil, "", err
		}
		if info.Size() > limit {
			_ = f.Close()
			return nil, "", errors.New("file too large in AppImage")
		}
		data, err := io.ReadAll(io.LimitReader(f, limit+1))
		_ = f.Close()
		if err != nil {
			return nil, "", err
		}
		if int64(len(data)) > limit {
			return nil, "", errors.New("file too large in AppImage")
		}
		return data, current, nil
	}
	return nil, "", errors.New("too many symlinks in AppImage")
}

// readAppImageIcon picks the icon file at the image root using the desktop
// entry's Icon= name and the same stem matching as extracted archives.
func readAppImageIcon(fsys fs.FS, de DesktopEntry, hints ...string) ([]byte, string, error) {
	icon := strings.TrimSpace(de.Icon)
	if icon != "" && strings.Contains(icon, "/") {
		candidate := strings.TrimPrefix(icon, "/")
		if data, resolved, err := readSquashfsFile(fsys, candidate, maxIconBytes); err == nil {
			return data, resolved, nil
		}
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, "", err
	}
	explicit := ""
	if icon != "" && !strings.Contains(icon, "/") {
		explicit = icon
	}
	allHints := append([]string{de.Name}, hints...)
	type candidate struct {
		rank    int
		extRank int
		order   int
		name    string
		data    []byte
	}
	best := candidate{rank: 1 << 30}
	for idx, e := range entries {
		if e.IsDir() {
			continue
		}
		base := e.Name()
		isDirIcon := strings.EqualFold(base, ".DirIcon")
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
			continue
		}
		data, resolved, err := readSquashfsFile(fsys, base, maxIconBytes)
		if err != nil {
			continue
		}
		ext := iconFileExt(resolved)
		if ext == "" {
			ext = iconFileExt(base)
		}
		if ext == "" {
			ext = sniffIconExt(data)
		}
		extRank := iconExtRank(ext)
		if extRank >= 99 {
			continue
		}
		c := candidate{rank: rank, extRank: extRank, order: idx, name: resolved, data: data}
		better := c.rank < best.rank ||
			(c.rank == best.rank && c.extRank < best.extRank) ||
			(c.rank == best.rank && c.extRank == best.extRank && c.order < best.order)
		if best.rank == 1<<30 || better {
			best = c
		}
	}
	if best.rank == 1<<30 {
		return nil, "", errors.New("no icon found in AppImage")
	}
	return best.data, best.name, nil
}
