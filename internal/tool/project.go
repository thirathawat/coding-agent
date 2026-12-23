// Package tool has the tools with which Claude works on a project.
package tool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// maxFileSize limits what the tools load into memory. Source files are much smaller.
const maxFileSize = 10 << 20

// Project is the directory that the agent works in.
type Project struct {
	// root is absolute and has no symbolic links.
	root string
}

// OpenProject returns the project in a directory.
func OpenProject(dir string) (Project, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return Project{}, fmt.Errorf("find the project: %w", err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return Project{}, fmt.Errorf("find the project: %w", err)
	}
	return Project{root}, nil
}

// ReadText returns the content of a text file in the project. A path that leads outside is an error, and the
// error for a missing file is fs.ErrNotExist.
func (p Project) ReadText(path string) (string, error) {
	file, err := p.locateInside(path)
	if err != nil {
		return "", err
	}
	return readText(file)
}

// ReadDir returns the sorted names in a directory of the project. A path that leads outside is an error, and
// the error for a missing directory is fs.ErrNotExist.
func (p Project) ReadDir(path string) ([]string, error) {
	dir, err := p.locateInside(path)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir.path)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names, nil
}

func (p Project) locateInside(path string) (file, error) {
	located, err := p.locate(path)
	if err != nil {
		return file{}, err
	}
	if located.isOutside {
		return file{}, fmt.Errorf("%s leads to %s, which is outside the project", path, located.path)
	}
	return located, nil
}

// file is the place that a path leads to.
type file struct {
	// path is absolute and has no symbolic links.
	path string
	// name is the path to show, which is relative for a file in the project.
	name      string
	isOutside bool
}

// locate follows the symbolic links in a path, so that a link can't hide that a file is outside the project.
// The file doesn't have to exist.
func (p Project) locate(path string) (file, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(p.root, path)
	}
	path, err := followLinks(filepath.Clean(path))
	if err != nil {
		return file{}, err
	}
	name, err := filepath.Rel(p.root, path)
	if err != nil || !filepath.IsLocal(name) {
		return file{path: path, name: path, isOutside: true}, nil
	}
	return file{path: path, name: name}, nil
}

// listFiles returns the sorted paths of the regular files in the project, relative to it. Links are left out,
// because they can lead outside. So are nested repositories, because they have their own ignored files.
func (p Project) listFiles(ctx context.Context) ([]string, error) {
	list := p.walk
	if p.isInRepository() {
		list = p.listWithGit
	}
	names, err := list(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, fmt.Errorf("list the files of the project: %w", err)
	}
	slices.Sort(names)
	names = slices.Compact(names)
	names = slices.DeleteFunc(names, func(name string) bool { return !p.hasFile(name) })
	return names, nil
}

func (p Project) isInRepository() bool {
	for dir := p.root; ; dir = filepath.Dir(dir) {
		if hasRepository(dir) {
			return true
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

// hasRepository reports whether a directory is the top of a Git repository.
func hasRepository(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// hasFile reports whether the path of a regular file is in the project, without a link or a nested repository
// on the way.
func (p Project) hasFile(name string) bool {
	path := filepath.Join(p.root, name)
	file, err := p.locate(path)
	if err != nil || file.isOutside || file.path != path {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	// Git takes a repository with a broken link to its data for a normal directory.
	for dir := filepath.Dir(path); dir != p.root; dir = filepath.Dir(dir) {
		if hasRepository(dir) {
			return false
		}
	}
	return true
}

// gitEnvironment returns the environment without the variables that make Git use another repository than the
// one of its directory.
func gitEnvironment() []string {
	return slices.DeleteFunc(os.Environ(), func(variable string) bool {
		name, _, _ := strings.Cut(variable, "=")
		return slices.Contains([]string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"}, name)
	})
}

// listWithGit returns the files that Git tracks or would add.
func (p Project) listWithGit(ctx context.Context) ([]string, error) {
	// The configuration of a repository can name programs. Git would run one to monitor the file system, or to
	// fetch missing objects from a remote repository.
	command := exec.CommandContext(ctx, "git", "-c", "core.fsmonitor=false",
		"ls-files", "-z", "--cached", "--others", "--exclude-standard")
	command.Dir = p.root
	command.Env = append(gitEnvironment(), "GIT_ALLOW_PROTOCOL=none")
	output, err := command.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, fmt.Errorf("git ls-files: %w: %s", err, bytes.TrimSpace(exit.Stderr))
	}
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(string(output), func(char rune) bool { return char == 0 }), nil
}

func (p Project) walk(ctx context.Context) ([]string, error) {
	var names []string
	err := filepath.WalkDir(p.root, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, fs.ErrPermission) {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.IsDir() && path != p.root && hasRepository(path) {
			return filepath.SkipDir
		}
		if entry.Type().IsRegular() {
			name, err := filepath.Rel(p.root, path)
			if err != nil {
				return err
			}
			names = append(names, name)
		}
		return nil
	})
	return names, err
}

// followLinks returns a clean absolute path without symbolic links. The end of the path can be missing.
func followLinks(path string) (string, error) {
	followed, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return followed, err
	}
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("%s is a broken link", path)
	}
	dir, err := followLinks(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, filepath.Base(path)), nil
}

// readText returns the content of a file, which must be text of a reasonable size.
func readText(file file) (string, error) {
	path, err := followLinks(file.path)
	if err != nil {
		return "", err
	}
	if path != file.path {
		return "", fmt.Errorf("%s changed in the meantime: it leads to another file now", file.name)
	}
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	// Reading a device or a pipe might never end.
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", file.name)
	}
	if info.Size() > maxFileSize {
		return "", fmt.Errorf("%s is too large, with %d bytes", file.name, info.Size())
	}
	content, err := os.ReadFile(file.path)
	if err != nil {
		return "", err
	}
	text := string(content)
	if strings.ContainsRune(text, 0) || !utf8.ValidString(text) {
		return "", fmt.Errorf("%s is not a text file in UTF-8", file.name)
	}
	return text, nil
}
