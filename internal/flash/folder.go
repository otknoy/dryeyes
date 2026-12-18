package flash

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type entry struct {
	name string
	dir  bool
}

type folder struct {
	path, selected string
	entries        []entry
	err            error
	showViewer     bool
}

func readFolder(path string) folder {
	f := folder{}
	path, f.err = filepath.Abs(path)
	if f.err != nil {
		return f
	}

	info, err := os.Stat(path)
	if err != nil {
		f.err = err
		return f
	}

	if !info.IsDir() {
		f.selected = path
		path = filepath.Dir(path)
	}

	f.path = path
	items, err := os.ReadDir(path)
	if err != nil {
		f.err = err
		return f
	}

	for _, item := range items {
		mode := item.Type()
		if mode&os.ModeSymlink != 0 {
			target, err := os.Stat(filepath.Join(path, item.Name()))
			if err != nil {
				continue
			}

			mode = target.Mode()
		}

		switch {
		case mode.IsDir():
			f.entries = append(f.entries, entry{item.Name(), true})
		case mode.IsRegular() && supported(item.Name()):
			f.entries = append(f.entries, entry{item.Name(), false})
		}
	}

	slices.SortFunc(f.entries, func(a, b entry) int {
		if a.dir != b.dir {
			if a.dir {
				return -1
			}
			return 1
		}
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.name), strings.ToLower(b.name)),
			cmp.Compare(a.name, b.name),
		)
	})
	if f.selected != "" && !slices.Contains(f.entries, entry{name: filepath.Base(f.selected)}) {
		f.err = fmt.Errorf("unsupported image: %s", filepath.Base(f.selected))
	}
	return f
}

func (f folder) visibleEntries(showHidden bool) (entries []entry, images []string) {
	for _, e := range f.entries {
		if !showHidden && strings.HasPrefix(e.name, ".") {
			continue
		}

		entries = append(entries, e)
		if !e.dir {
			images = append(images, filepath.Join(f.path, e.name))
		}
	}
	return entries, images
}

func supported(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}
