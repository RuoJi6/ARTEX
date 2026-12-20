package intercept

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// scriptFS is the filesystem view used by static script capture.
//
// A nil *scriptFS is the unchanged non-sandbox behavior: paths are host paths
// and are read directly.
//
// A non-nil *scriptFS models a sandbox in which the command runs inside a
// container whose containerRoot (e.g. "/workspace") is bind-mounted from
// hostRoot on the control plane. In that mode every logical path produced by
// static analysis is a container path. Only paths lexically inside
// containerRoot can be mapped, and all filesystem access is confined to
// hostRoot through os.Root, so neither ".." nor a symlink inside the workspace
// can make the reviewer read a control-plane file outside the workspace.
type scriptFS struct {
	containerRoot string
	hostRoot      string
	root          *os.Root
	rootErr       error
}

func normalizeContainerRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" || !strings.HasPrefix(root, "/") {
		return ""
	}
	root = path.Clean(root)
	if root == "/" {
		// Mapping the whole container filesystem would make every absolute
		// path look like a workspace path.
		return ""
	}
	return root
}

func normalizeHostRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	absolute = filepath.Clean(absolute)
	if absolute == string(filepath.Separator) {
		return ""
	}
	return absolute
}

// newScriptFS returns nil (host passthrough) unless both roots are set.
func newScriptFS(containerRoot, hostRoot string) *scriptFS {
	containerRoot, hostRoot = normalizeContainerRoot(containerRoot), normalizeHostRoot(hostRoot)
	if containerRoot == "" || hostRoot == "" {
		return nil
	}
	f := &scriptFS{containerRoot: containerRoot, hostRoot: hostRoot}
	f.root, f.rootErr = os.OpenRoot(hostRoot)
	return f
}

func (f *scriptFS) Close() {
	if f != nil && f.root != nil {
		_ = f.root.Close()
	}
}

// logicalDir converts the review working directory into the namespace used by
// static analysis. In sandbox mode the control plane records host directories
// (e.g. /app/data/tasks/127/i42); the command sees /workspace/i42. A directory
// that is neither inside the host root nor the container root is unknown.
func (f *scriptFS) logicalDir(dir string) string {
	if f == nil || dir == "" {
		return dir
	}
	if strings.HasPrefix(dir, "/") {
		if _, ok := f.containerRel(dir); ok {
			return path.Clean(dir)
		}
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(f.hostRoot, absolute)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return ""
	}
	if rel == "." {
		return f.containerRoot
	}
	return path.Join(f.containerRoot, filepath.ToSlash(rel))
}

// containerRel returns the root-relative name of a container path, or false
// when the cleaned path is outside containerRoot.
func (f *scriptFS) containerRel(name string) (string, bool) {
	if !strings.HasPrefix(name, "/") {
		return "", false
	}
	clean := path.Clean(name)
	if clean == f.containerRoot {
		return ".", true
	}
	rel, ok := strings.CutPrefix(clean, f.containerRoot+"/")
	if !ok || rel == "" {
		return "", false
	}
	return rel, true
}

func (f *scriptFS) resolve(name string) (string, error) {
	rel, ok := f.containerRel(name)
	if !ok {
		return "", &fs.PathError{Op: "stat", Path: name, Err: fmt.Errorf("沙箱容器路径不在工作区 %s 映射范围内，无法读取实际执行文件", f.containerRoot)}
	}
	if f.rootErr != nil {
		return "", &fs.PathError{Op: "stat", Path: name, Err: fmt.Errorf("沙箱工作区宿主目录不可用：%w", f.rootErr)}
	}
	return filepath.FromSlash(rel), nil
}

// stat follows symlinks only while they stay inside the workspace root.
func (f *scriptFS) stat(name string) (fs.FileInfo, error) {
	if f == nil {
		return os.Stat(name)
	}
	rel, err := f.resolve(name)
	if err != nil {
		return nil, err
	}
	info, err := f.root.Stat(rel)
	if err != nil {
		return nil, relabelPathError(err, name)
	}
	return info, nil
}

func (f *scriptFS) readScript(name string) ([]byte, error) {
	if f == nil {
		return readScript(name)
	}
	rel, err := f.resolve(name)
	if err != nil {
		return nil, err
	}
	// Stat first so a FIFO or device is never opened.
	info, err := f.root.Stat(rel)
	if err != nil {
		return nil, relabelPathError(err, name)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("不是普通文件")
	}
	if info.Size() > maxReviewScriptBytes {
		return nil, fmt.Errorf("脚本超过完整快照限制（1 MiB）")
	}
	file, err := f.root.Open(rel)
	if err != nil {
		return nil, relabelPathError(err, name)
	}
	defer file.Close()
	// Re-check the opened file: the path may have been swapped after Stat.
	if opened, err := file.Stat(); err != nil || !opened.Mode().IsRegular() {
		return nil, fmt.Errorf("不是普通文件")
	}
	return io.ReadAll(io.LimitReader(file, maxReviewScriptBytes+1))
}

// relabelPathError reports the container path the command used rather than a
// root-relative host name, while preserving os.IsNotExist semantics.
func relabelPathError(err error, name string) error {
	if pathErr, ok := err.(*fs.PathError); ok {
		return &fs.PathError{Op: pathErr.Op, Path: name, Err: pathErr.Err}
	}
	return err
}
