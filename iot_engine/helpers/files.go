package helpers

import (
	"errors"
	"io/fs"
	"path"
	"strings"
)

// File is one file read from a spec folder.
type File struct {
	Name    string // path relative to the folder, with forward slashes
	Content string
}

// ReadFiles returns every file under fsys that has one of the given
// extensions, in a stable (lexical) order. Hidden files and folders are
// skipped. A folder that does not exist reads as empty.
func ReadFiles(fsys fs.FS, extensions ...string) ([]File, error) {
	var files []File
	err := fs.WalkDir(fsys, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			if name == "." && errors.Is(err, fs.ErrNotExist) {
				return fs.SkipAll
			}
			return err
		}
		hidden := name != "." && strings.HasPrefix(entry.Name(), ".")
		if entry.IsDir() {
			if hidden {
				return fs.SkipDir
			}
			return nil
		}
		if hidden || !hasExtension(name, extensions) {
			return nil
		}
		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		files = append(files, File{Name: name, Content: string(content)})
		return nil
	})
	return files, err
}

func hasExtension(name string, extensions []string) bool {
	extension := strings.ToLower(path.Ext(name))
	for _, candidate := range extensions {
		if extension == candidate {
			return true
		}
	}
	return false
}
