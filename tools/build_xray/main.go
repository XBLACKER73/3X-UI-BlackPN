// Command build_xray builds the patched Xray-core binary used by this fork.
//
// It copies the pinned upstream module from the Go module cache into a
// temporary directory, overlays the files under third_party/xray-core, and
// runs `go build ./main` there. This keeps the panel module's dependency graph
// untouched while shipping a core that understands the top-level "rateLimits"
// config section and enforces upload/download caps per user and inbound.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	out := flag.String("o", "", "output binary path (default .cache/xray-e2e/xray[.exe])")
	patches := flag.String("patches", "third_party/xray-core", "directory of files to overlay onto the xray-core module")
	goos := flag.String("goos", "", "target GOOS (empty = host)")
	goarch := flag.String("goarch", "", "target GOARCH (empty = host)")
	goarm := flag.String("goarm", "", "target GOARM for arm targets")
	module := flag.String("module", "github.com/xtls/xray-core", "xray-core module path")
	flag.Parse()

	if err := run(*out, *patches, *goos, *goarch, *goarm, *module); err != nil {
		fmt.Fprintln(os.Stderr, "build_xray:", err)
		os.Exit(1)
	}
}

func run(out, patches, goos, goarch, goarm, module string) error {
	if out == "" {
		out = filepath.Join(".cache", "xray-e2e", "xray")
		if goos == "windows" || (goos == "" && os.PathSeparator == '\\') {
			out += ".exe"
		}
	}
	absOut, err := filepath.Abs(out)
	if err != nil {
		return err
	}
	absPatches, err := filepath.Abs(patches)
	if err != nil {
		return err
	}
	if info, statErr := os.Stat(absPatches); statErr != nil || !info.IsDir() {
		return fmt.Errorf("patch directory %q not found (run from the repository root)", patches)
	}

	src, err := moduleDir(module)
	if err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "xray-core-build-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	if err := copyTree(src, tmp); err != nil {
		return fmt.Errorf("copy upstream module: %w", err)
	}
	if err := overlayTree(absPatches, tmp); err != nil {
		return fmt.Errorf("apply overlay: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(absOut), 0o755); err != nil {
		return err
	}
	cmd := exec.CommandContext(context.Background(), "go", "build", "-o", absOut, "./main")
	cmd.Dir = tmp
	cmd.Env = setEnv(os.Environ(), map[string]string{
		"GOOS":        goos,
		"GOARCH":      goarch,
		"GOARM":       goarm,
		"CGO_ENABLED": "0",
	})
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("go build patched xray-core: %w", err)
	}
	return nil
}

// moduleDir returns the extracted module directory from the Go module cache,
// downloading the module first when only go.mod is cached.
func moduleDir(module string) (string, error) {
	list := func() (string, error) {
		out, err := exec.CommandContext(context.Background(), "go", "list", "-m", "-f", "{{.Dir}}", module).Output()
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	}
	src, err := list()
	if err == nil && src != "" && src != "." {
		return src, nil
	}
	if dlErr := exec.CommandContext(context.Background(), "go", "mod", "download", module).Run(); dlErr != nil {
		return "", fmt.Errorf("download %s into the Go module cache (run from the repository root): %w", module, dlErr)
	}
	src, err = list()
	if err != nil {
		return "", fmt.Errorf("locate %s in the Go module cache (run from the repository root): %w", module, err)
	}
	if src == "" || src == "." {
		return "", fmt.Errorf("module %s has no source in the Go module cache; run `go mod download %s` first", module, module)
	}
	return src, nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o644)
		if info.Mode()&0o111 != 0 {
			mode = 0o755
		}
		return copyFile(path, target, mode)
	})
}

func overlayTree(patches, dst string) error {
	return filepath.WalkDir(patches, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") {
			return nil
		}
		rel, err := filepath.Rel(patches, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return copyFile(path, target, 0o644)
	})
}

func copyFile(src, dst string, mode fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	// Remove first so a previously copied read-only file can be replaced.
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// setEnv returns env with the provided keys replaced (empty values remove the
// key). Matching is case-insensitive so Windows environments behave the same.
func setEnv(env []string, updates map[string]string) []string {
	result := make([]string, 0, len(env)+len(updates))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		replaced := false
		for updateKey := range updates {
			if strings.EqualFold(key, updateKey) {
				replaced = true
				break
			}
		}
		if !replaced {
			result = append(result, entry)
		}
	}
	for key, value := range updates {
		if value != "" {
			result = append(result, key+"="+value)
		}
	}
	return result
}
