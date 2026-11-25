package posix

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/supanadit/ezx/domain"
	"github.com/supanadit/ezx/pkg/fsx"
)

// FileProvisioner applies file-provision rules to the local filesystem.
type FileProvisioner struct{}

// Provision applies each FileProvision rule to its target file.
func (FileProvisioner) Provision(files []domain.FileProvision) error { return ProvisionFiles(files) }

// ProvisionFiles applies each FileProvision rule to its target file on the
// local filesystem.
func ProvisionFiles(files []domain.FileProvision) error {
	for _, fp := range files {
		if err := provisionFile(fp); err != nil {
			return fmt.Errorf("provision file %q: %w", fp.Path, err)
		}
	}
	return nil
}

// provisionFile applies a single FileProvision rule.
func provisionFile(fp domain.FileProvision) error {
	if fp.Path == "" {
		return errors.New("FileProvision.Path is required")
	}
	if !envConditionMet(fp.When, os.Environ()) {
		return nil
	}

	baseTarget := expandEnvVars(fp.Path, nil)

	// CreateOnly: skip if the target already exists (don't clobber user configs).
	if fp.CreateOnly {
		if _, err := os.Stat(baseTarget); err == nil {
			return nil
		}
	}

	// ProcessFunc takes full control of file processing.
	if fp.ProcessFunc != nil {
		editor := newFileEditor(baseTarget)
		if err := fp.ProcessFunc(editor, os.Environ()); err != nil {
			return err
		}
		return applyPermissionAndOwner(baseTarget, fp.Permission, fp.Owner)
	}

	// ContentFunc generates the entire file content.
	if fp.ContentFunc != nil {
		editor := newFileEditor(baseTarget)
		content, err := fp.ContentFunc(editor, os.Environ())
		if err != nil {
			return err
		}
		if err := ensureParentDir(baseTarget); err != nil {
			return err
		}
		if err := os.WriteFile(baseTarget, []byte(content), 0o644); err != nil {
			return err
		}
		return applyPermissionAndOwner(baseTarget, fp.Permission, fp.Owner)
	}

	for _, op := range fp.Operations {
		if !envConditionMet(op.When, os.Environ()) {
			continue
		}
		if op.FromEnv != "" && op.FromEnvPattern != "" {
			return errors.New("FromEnv and FromEnvPattern are mutually exclusive")
		}
		if err := (FileOperationApplier{}).Apply(op, fp.Path, fp.Permission, fp.Owner); err != nil {
			return err
		}
	}

	// For static paths (no per-source interpolation), apply Permission/Owner once.
	// FileOpCopy with ${value} paths applies them per-file inside applyOperation.
	if !strings.Contains(fp.Path, "${") {
		if err := applyPermissionAndOwner(baseTarget, fp.Permission, fp.Owner); err != nil {
			return err
		}
	}
	return nil
}

// applyPermissionAndOwner sets the file permission and ownership if specified.
func applyPermissionAndOwner(target string, permission os.FileMode, owner string) error {
	if permission != 0 {
		if err := os.Chmod(target, permission); err != nil {
			return err
		}
	}
	if owner != "" {
		if err := fsx.Chown(target, owner); err != nil {
			return err
		}
	}
	return nil
}
