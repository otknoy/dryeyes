package flash

import (
	"fmt"
	"io/fs"
	"path"

	"github.com/hajimehoshi/ebiten/v2"
)

func droppedPath(files fs.FS, dir string) (string, error) {
	entries, err := fs.ReadDir(files, dir)
	if err != nil {
		return "", err
	}

	for _, entry := range entries {
		if entry.IsDir() {
			name := path.Join(dir, entry.Name())
			file, err := files.Open(name)
			if err != nil {
				return "", err
			}

			local, given := file.(ebiten.AbsPather)
			_ = file.Close()
			if given {
				return local.AbsPath(), nil
			}
			// A drop from different folders can introduce virtual parents.
			found, err := droppedPath(files, name)
			if err != nil || found != "" {
				return found, err
			}
		} else if entry.Type().IsRegular() && supported(entry.Name()) {
			if local, ok := entry.(ebiten.AbsPather); ok {
				return local.AbsPath(), nil
			}
		}
	}
	return "", nil
}

func readDrop(files fs.FS) folder {
	name, err := droppedPath(files, ".")
	if err != nil {
		return folder{err: err}
	}

	if name == "" {
		return folder{err: fmt.Errorf("drop a folder or a JPEG, PNG, or WebP image")}
	}

	f := readFolder(name)
	f.showViewer = true
	return f
}
