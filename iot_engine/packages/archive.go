package packages

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

// Limits for a package archive. They keep a hostile archive from filling
// the disk.
const (
	MaxArchiveBytes  = 256 << 20
	MaxUnpackedBytes = 1 << 30
	MaxFiles         = 20000
)

// FileName is the archive name of a package: name-version[-os-arch].tar.gz.
func (p *Package) FileName() string {
	name := p.Name + "-" + p.Version
	if p.Platform != "" {
		name += "-" + strings.ReplaceAll(p.Platform, "/", "-")
	}
	return name + ".tar.gz"
}

// Build packs the package folder dir into outDir and returns the archive's
// path and SHA-256. The archive is reproducible: same content, same bytes.
func Build(dir, outDir string) (archive, checksum string, err error) {
	pkg, err := Read(dir)
	if err != nil {
		return "", "", err
	}
	if pkg.Type == TypeDriver {
		program, _, _ := pkg.Program()
		if strings.HasPrefix(pkg.Command[0], "./") {
			if info, statErr := os.Stat(program); statErr != nil || info.IsDir() {
				return "", "", fmt.Errorf("package %s: its command %s does not exist; build the program first", pkg.Name, pkg.Command[0])
			}
		}
	}
	var buffer bytes.Buffer
	compressed, _ := gzip.NewWriterLevel(&buffer, gzip.BestCompression)
	writer := tar.NewWriter(compressed)
	err = filepath.WalkDir(dir, func(file string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, _ := filepath.Rel(dir, file)
		if relative == "." {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !entry.IsDir() {
			return fmt.Errorf("%s: only plain files and folders can be packaged", relative)
		}
		header := &tar.Header{Name: filepath.ToSlash(relative), ModTime: time.Unix(0, 0), Format: tar.FormatPAX}
		if entry.IsDir() {
			header.Typeflag, header.Mode, header.Name = tar.TypeDir, 0o755, header.Name+"/"
			return writer.WriteHeader(header)
		}
		header.Typeflag, header.Size, header.Mode = tar.TypeReg, info.Size(), 0o644
		if info.Mode()&0o111 != 0 {
			header.Mode = 0o755
		}
		if err := writer.WriteHeader(header); err != nil {
			return err
		}
		source, err := os.Open(file)
		if err != nil {
			return err
		}
		defer source.Close()
		_, err = io.Copy(writer, source)
		return err
	})
	if err != nil {
		return "", "", err
	}
	if err := writer.Close(); err != nil {
		return "", "", err
	}
	if err := compressed.Close(); err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", "", err
	}
	archive = filepath.Join(outDir, pkg.FileName())
	if err := os.WriteFile(archive, buffer.Bytes(), 0o644); err != nil {
		return "", "", err
	}
	digest := sha256.Sum256(buffer.Bytes())
	return archive, hex.EncodeToString(digest[:]), nil
}

// ReadArchive returns the package.yaml of an archive without unpacking it.
func ReadArchive(content []byte) (*Package, error) {
	var found *Package
	err := walkArchive(content, func(header *tar.Header, body io.Reader) error {
		if header.Name == ManifestFile {
			raw, err := io.ReadAll(io.LimitReader(body, 1<<20))
			if err != nil {
				return err
			}
			found, err = Parse(raw)
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if found == nil {
		return nil, fmt.Errorf("the archive has no %s at its top level", ManifestFile)
	}
	return found, nil
}

// Extract unpacks an archive into dest, which must not exist yet. Entries
// that would land outside dest, links and special files are refused.
func Extract(content []byte, dest string) error {
	if _, err := os.Stat(dest); err == nil {
		return fmt.Errorf("%s already exists", dest)
	}
	// Unpack next to the destination and move into place, so that a failed
	// install leaves nothing half-written behind.
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(filepath.Dir(dest), ".unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	err = walkArchive(content, func(header *tar.Header, body io.Reader) error {
		target := filepath.Join(staging, filepath.FromSlash(header.Name))
		if header.Typeflag == tar.TypeDir {
			return os.MkdirAll(target, 0o755)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if header.Mode&0o111 != 0 {
			mode = 0o755
		}
		file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		defer file.Close()
		_, err = io.Copy(file, body)
		return err
	})
	if err != nil {
		return err
	}
	return os.Rename(staging, dest)
}

// walkArchive checks every entry of an archive and hands the safe ones to
// visit.
func walkArchive(content []byte, visit func(header *tar.Header, body io.Reader) error) error {
	if len(content) > MaxArchiveBytes {
		return fmt.Errorf("the archive is larger than %d MB", MaxArchiveBytes>>20)
	}
	compressed, err := gzip.NewReader(bytes.NewReader(content))
	if err != nil {
		return fmt.Errorf("not a .tar.gz archive: %v", err)
	}
	reader := tar.NewReader(compressed)
	var files int
	var unpacked int64
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the archive is damaged: %v", err)
		}
		name := header.Name
		clean := path.Clean(name)
		if name == "" || path.IsAbs(name) || strings.Contains(name, "\\") || clean == ".." || strings.HasPrefix(clean, "../") || clean != strings.TrimSuffix(name, "/") {
			return fmt.Errorf("the archive holds an unsafe path %q", name)
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeDir {
			return fmt.Errorf("the archive holds %q, which is not a plain file or folder", name)
		}
		files++
		unpacked += header.Size
		if files > MaxFiles || unpacked > MaxUnpackedBytes {
			return fmt.Errorf("the archive unpacks to too much")
		}
		header.Name = clean
		if err := visit(header, io.LimitReader(reader, header.Size)); err != nil {
			return err
		}
	}
}
