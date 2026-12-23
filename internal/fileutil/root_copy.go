package fileutil

import (
	"context"
	"errors"
	"os"
)

// ResolveConfiguredRoot is a placeholder: it returns path unresolved.
func ResolveConfiguredRoot(path string) (string, error) { return path, nil }

// CopyDirUnderRoot is a placeholder with the current path-based behavior.
func CopyDirUnderRoot(ctx context.Context, src, _, dst string) error {
	return CopyDir(ctx, src, dst)
}

// CopyDirBetweenRoots is a placeholder with the current path-based behavior.
func CopyDirBetweenRoots(ctx context.Context, src, dst *os.Root) error {
	if src == nil || dst == nil {
		return errors.New("copy directory between roots: nil root")
	}
	return CopyDir(ctx, src.Name(), dst.Name())
}
